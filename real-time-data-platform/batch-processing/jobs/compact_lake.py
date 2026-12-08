"""Compact landing Parquet into the curated zone. PySpark only.

There is no Scala source for this job. See lake/LAKE-LAYOUT.md.

  spark-submit compact_lake.py \
      --landing /lake/landing --landing-layout hive \
      --curated /lake/curated --run-id RUN

`--landing-layout hive` reads table=/date=/hour=/. `--landing-layout cdc`
reads the existing sink layout raw/<table>/date=/. Repeat `--landing` to
read both. A missing landing path is skipped.

Curated files are written under `<curated>/_tmp/<run_id>/`, checked, then
moved to `<curated>/table=<table>/date=<YYYY-MM-DD>/`. The manifest at
`<curated>/_manifests/<run_id>.json` is written after the move.
"""
from __future__ import annotations

import argparse
import json
import os
import sys
import time
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

# Same bounds as dataplatform.lake.zones. Tests assert these numbers match.
TARGET_MIN_BYTES = 128 * 1024 * 1024
TARGET_MAX_BYTES = 256 * 1024 * 1024
ROW_GROUP_BYTES = 128 * 1024 * 1024
KEYS = {"customers": "customer_id", "orders": "order_id", "payments": "payment_id"}


def schema_evolution_error(previous: list[str] | None, current: list[str]) -> str | None:
    """Additive columns are allowed. A drop or a rename fails the run."""
    if not previous:
        return None
    missing = [c for c in previous if c not in current]
    if missing:
        return "refusing in-place drop or rename of: " + ", ".join(missing)
    return None


def file_size_report(files: list[tuple[str, int]]) -> dict:
    over = [{"path": p, "bytes": n} for p, n in files if n > TARGET_MAX_BYTES]
    under = [{"path": p, "bytes": n} for p, n in files if n < TARGET_MIN_BYTES]
    return {
        "file_count": len(files),
        "target_min_bytes": TARGET_MIN_BYTES,
        "target_max_bytes": TARGET_MAX_BYTES,
        "over_max": over,
        "under_target": under,
        "pass": not over,
    }


def _local(uri: str) -> Path | None:
    if uri.startswith("file://"):
        return Path(uri[len("file://"):])
    if "://" in uri:
        return None
    return Path(uri)


def _configure_s3a(spark) -> None:
    conf = spark._jsc.hadoopConfiguration()
    endpoint = os.environ.get("S3_ENDPOINT", "http://minio:9000")
    conf.set("fs.s3a.endpoint", endpoint)
    conf.set("fs.s3a.path.style.access", "true")
    conf.set("fs.s3a.connection.ssl.enabled", "false" if endpoint.startswith("http://") else "true")
    access = os.environ.get("S3_ACCESS_KEY", "")
    if access:
        conf.set("fs.s3a.access.key", access)
        conf.set("fs.s3a.secret.key", os.environ.get("S3_SECRET_KEY", ""))
    conf.set("fs.s3a.endpoint.region", os.environ.get("S3_REGION", "us-east-1"))
    conf.set("fs.s3a.impl", "org.apache.hadoop.fs.s3a.S3AFileSystem")


def _s3a_fs(spark, uri: str):
    jvm = spark._jvm
    return jvm.org.apache.hadoop.fs.FileSystem.get(jvm.java.net.URI(uri), spark._jsc.hadoopConfiguration())


def latest_manifest_remote(spark, curated: str) -> dict | None:
    jvm = spark._jvm
    fs = _s3a_fs(spark, curated)
    path_of = jvm.org.apache.hadoop.fs.Path
    directory = path_of(curated.rstrip("/") + "/_manifests")
    if not fs.exists(directory):
        return None
    found = []
    for status in fs.listStatus(directory):
        name = status.getPath().getName()
        if not name.endswith(".json"):
            continue
        stream = fs.open(status.getPath())
        scanner = jvm.java.util.Scanner(stream, "UTF-8").useDelimiter("\\A")
        text = scanner.next() if scanner.hasNext() else ""
        scanner.close()
        stream.close()
        found.append(json.loads(text))
    if not found:
        return None
    return max(found, key=lambda body: body.get("finished_at", ""))


def upload_partitions(spark, tmp: Path, curated_uri: str) -> list[dict]:
    """Copy a local staged tree onto s3a. The staged files are the temp prefix."""
    jvm = spark._jvm
    fs = _s3a_fs(spark, curated_uri)
    path_of = jvm.org.apache.hadoop.fs.Path
    partitions = []
    for table_dir in sorted(p for p in tmp.glob("table=*") if p.is_dir()):
        table = table_dir.name.split("=", 1)[1]
        for date_dir in sorted(p for p in table_dir.glob("date=*") if p.is_dir()):
            day = date_dir.name.split("=", 1)[1]
            dest_uri = curated_uri.rstrip("/") + f"/{table_dir.name}/{date_dir.name}"
            dest = path_of(dest_uri)
            if fs.exists(dest):
                fs.delete(dest, True)
            fs.mkdirs(dest)
            files = []
            total = 0
            for src in sorted(date_dir.glob("*.parquet")):
                target = path_of(dest_uri + "/" + src.name)
                fs.copyFromLocalFile(False, True, path_of(str(src.resolve())), target)
                files.append(f"{table_dir.name}/{date_dir.name}/{src.name}")
                total += src.stat().st_size
            partitions.append({"table": table, "date": day, "files": files, "bytes": total})
    return partitions


def write_manifest_remote(spark, curated_uri: str, run_id: str, body: str) -> None:
    jvm = spark._jvm
    fs = _s3a_fs(spark, curated_uri)
    path_of = jvm.org.apache.hadoop.fs.Path
    path = path_of(curated_uri.rstrip("/") + f"/_manifests/{run_id}.json")
    parent = path.getParent()
    if not fs.exists(parent):
        fs.mkdirs(parent)
    stream = fs.create(path, True)
    stream.write(jvm.java.lang.String(body).getBytes("UTF-8"))
    stream.close()


def latest_manifest(curated: str) -> dict | None:
    root = _local(curated)
    if root is None:
        return None
    directory = root / "_manifests"
    if not directory.is_dir():
        return None
    found = []
    for path in directory.glob("*.json"):
        body = json.loads(path.read_text())
        found.append(body)
    if not found:
        return None
    return max(found, key=lambda b: b.get("finished_at", ""))


def compaction_lineage_event(namespace: str, run_id: str, table: str, landing: str, curated: str,
                             event_type: str, ts: float) -> dict:
    when = datetime.fromtimestamp(ts, tz=timezone.utc).isoformat()
    return {
        "eventType": event_type,
        "eventTime": when,
        "producer": "https://github.com/yansigit/platform-labs/tree/main/real-time-data-platform",
        "schemaURL": "https://openlineage.io/spec/2-0-2/OpenLineage.json#/definitions/RunEvent",
        "run": {"runId": run_id, "facets": {}},
        "job": {"namespace": namespace, "name": f"lake_ingest.compact.{table}", "facets": {}},
        "inputs": [{"namespace": "s3://rtdp-lake", "name": f"landing/{table}"}],
        "outputs": [{"namespace": "s3://rtdp-lake", "name": f"curated/table={table}"}],
    }


def _emit(event: dict) -> None:
    url = os.environ.get("OPENLINEAGE_URL", "")
    if not url:
        return
    data = json.dumps(event).encode()
    req = urllib.request.Request(url.rstrip("/") + "/api/v1/lineage", data=data,
                                 headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=10) as resp:
        if resp.status >= 300:
            raise RuntimeError(f"lineage post failed: {resp.status}")


def _read_one(spark, path: str, layout: str, tables: list[str]):
    from pyspark.sql import functions as F

    frames = []
    if layout == "hive":
        try:
            frames.append(spark.read.option("mergeSchema", "true").option("basePath", path).parquet(path))
        except Exception as exc:  # noqa: BLE001 - an empty landing prefix is not a failed compaction
            print(f"skip landing {path}: {type(exc).__name__}: {exc}", file=sys.stderr)
    elif layout == "cdc":
        for table in tables:
            child = path.rstrip("/") + "/" + table
            try:
                frames.append(spark.read.option("mergeSchema", "true").parquet(child).withColumn("table", F.lit(table)))
            except Exception as exc:  # noqa: BLE001
                print(f"skip landing {child}: {type(exc).__name__}: {exc}", file=sys.stderr)
    else:
        raise SystemExit(f"unknown landing layout {layout}")
    return frames


def _dedupe(df, tables: list[str]):
    from pyspark.sql import Window
    from pyspark.sql import functions as F

    present = [r.table for r in df.select("table").distinct().collect()]
    wanted = [t for t in present if not tables or t in tables]
    parts = []
    for table in wanted:
        key = KEYS[table]
        sub = df.where(F.col("table") == table)
        if key not in sub.columns:
            raise SystemExit(f"{table} landing has no {key}")
        if "_lsn" not in sub.columns or "_kafka_offset" not in sub.columns or "_op" not in sub.columns:
            raise SystemExit(f"{table} landing is missing _lsn, _kafka_offset, or _op")
        window = Window.partitionBy(key).orderBy(F.col("_lsn").desc_nulls_last(), F.col("_kafka_offset").desc())
        parts.append(
            sub.withColumn("_rn", F.row_number().over(window))
            .where("_rn = 1 AND _op <> 'd'")
            .drop("_rn"))
    if not parts:
        return None
    out = parts[0]
    for part in parts[1:]:
        out = out.unionByName(part, allowMissingColumns=True)
    return out


def _write(spark, df, tmp: str) -> None:
    (df.repartition("table", "date")
       .write.mode("overwrite")
       .partitionBy("table", "date")
       .option("compression", "zstd")
       .parquet(tmp))


def _parquet_files(root: Path) -> list[tuple[str, int]]:
    found = []
    if not root.exists():
        return found
    for path in root.rglob("*.parquet"):
        found.append((str(path), path.stat().st_size))
    return found


def _move_local(tmp: Path, curated: Path) -> list[dict]:
    partitions = []
    for table_dir in sorted(p for p in tmp.glob("table=*") if p.is_dir()):
        table = table_dir.name.split("=", 1)[1]
        for date_dir in sorted(p for p in table_dir.glob("date=*") if p.is_dir()):
            day = date_dir.name.split("=", 1)[1]
            dest = curated / table_dir.name / date_dir.name
            if dest.exists():
                for old in dest.glob("*"):
                    if old.is_file():
                        old.unlink()
            else:
                dest.mkdir(parents=True, exist_ok=True)
            files = []
            rows_bytes = 0
            for src in date_dir.glob("*.parquet"):
                target = dest / src.name
                os.replace(src, target)
                files.append(str(target.relative_to(curated)))
                rows_bytes += target.stat().st_size
            partitions.append({"table": table, "date": day, "files": files, "bytes": rows_bytes})
    return partitions


def main(argv=None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--landing", action="append", required=True, help="path, repeated for each landing prefix")
    parser.add_argument("--landing-layout", action="append", required=True,
                        help="hive or cdc, one per --landing, same order")
    parser.add_argument("--curated", required=True)
    parser.add_argument("--run-id", required=True)
    parser.add_argument("--table", action="append", default=[])
    args = parser.parse_args(argv)
    if len(args.landing) != len(args.landing_layout):
        print("--landing and --landing-layout must be paired", file=sys.stderr)
        return 2
    curated_path = _local(args.curated)
    remote = curated_path is None
    if remote and not args.curated.startswith("s3a://"):
        print("curated must be a local path or an s3a:// URI", file=sys.stderr)
        return 2

    from pyspark.sql import SparkSession
    from pyspark.sql import functions as F

    started = time.time()
    builder = (SparkSession.builder.appName(f"rtdp-compact-{args.run_id}")
               .config("spark.sql.parquet.compression.codec", "zstd")
               .config("spark.hadoop.parquet.enable.dictionary", "true")
               .config("spark.hadoop.parquet.block.size", str(ROW_GROUP_BYTES))
               .config("spark.hadoop.parquet.page.size", str(1024 * 1024))
               .config("spark.sql.shuffle.partitions", os.environ.get("SPARK_SHUFFLE_PARTITIONS", "4"))
               .config("spark.ui.enabled", "false"))
    if os.environ.get("SPARK_MASTER"):
        builder = builder.master(os.environ["SPARK_MASTER"])
    if os.environ.get("SPARK_JARS"):
        builder = builder.config("spark.jars", os.environ["SPARK_JARS"])
    spark = builder.getOrCreate()
    spark.sparkContext.setLogLevel("ERROR")
    if remote or any(path.startswith("s3a://") for path in args.landing):
        _configure_s3a(spark)
    frames = []
    tables = args.table or list(KEYS)
    for path, layout in zip(args.landing, args.landing_layout):
        frames.extend(_read_one(spark, path, layout, tables))
    if not frames:
        result = {"run_id": args.run_id, "rows_in": 0, "rows_out": 0, "partitions": [], "status": "empty"}
        print("RESULT " + json.dumps(result), flush=True)
        spark.stop()
        return 0
    landing_df = frames[0]
    for extra in frames[1:]:
        landing_df = landing_df.unionByName(extra, allowMissingColumns=True)
    rows_in = landing_df.count()
    deduped = _dedupe(landing_df, args.table)
    if deduped is None:
        result = {"run_id": args.run_id, "rows_in": rows_in, "rows_out": 0, "partitions": [], "status": "empty"}
        print("RESULT " + json.dumps(result), flush=True)
        spark.stop()
        return 0
    if "hour" in deduped.columns:
        deduped = deduped.drop("hour")
    if "date" not in deduped.columns:
        deduped = deduped.withColumn("date", F.to_date("created_at"))
    deduped = deduped.withColumn("date", F.to_date("date"))
    current_columns = list(deduped.columns)
    previous = latest_manifest_remote(spark, args.curated) if remote else latest_manifest(args.curated)
    error = schema_evolution_error(None if previous is None else previous.get("columns"), current_columns)
    if error:
        print(error, file=sys.stderr)
        spark.stop()
        return 2
    stage_root = curated_path if curated_path is not None else Path(os.environ.get("COMPACT_STAGE", "/tmp/rtdp-compact-stage"))
    tmp = stage_root / "_tmp" / args.run_id
    if tmp.exists():
        for child in sorted(tmp.rglob("*"), reverse=True):
            if child.is_file():
                child.unlink()
            elif child.is_dir():
                child.rmdir()
    tmp.mkdir(parents=True, exist_ok=True)
    _write(spark, deduped, str(tmp))
    written = _parquet_files(tmp)
    gate = file_size_report(written)
    if not gate["pass"]:
        print("file size gate failed: " + json.dumps(gate["over_max"]), file=sys.stderr)
        spark.stop()
        return 1
    if remote:
        partitions = upload_partitions(spark, tmp, args.curated)
        final_files = [(name, size) for name, size in written]
    else:
        partitions = _move_local(tmp, curated_path)
        final_files = [(str(curated_path / rel), (curated_path / rel).stat().st_size)
                       for part in partitions for rel in part["files"]]
    gate = file_size_report(final_files)
    rows_out = deduped.count()
    finished = datetime.now(timezone.utc).isoformat()
    manifest = {
        "run_id": args.run_id,
        "finished_at": finished,
        "columns": current_columns,
        "compression": "zstd",
        "dictionary_encoding": True,
        "row_group_bytes_configured": ROW_GROUP_BYTES,
        "rows_in": rows_in,
        "partitions": partitions,
        "file_size_gate": gate,
    }
    body = json.dumps(manifest, indent=2)
    if remote:
        write_manifest_remote(spark, args.curated, args.run_id, body)
    else:
        manifest_dir = curated_path / "_manifests"
        manifest_dir.mkdir(parents=True, exist_ok=True)
        (manifest_dir / f"{args.run_id}.json").write_text(body)
    namespace = os.environ.get("LINEAGE_NAMESPACE", "real-time-data-platform")
    now = time.time()
    for table in sorted({p["table"] for p in partitions}):
        for kind in ("START", "COMPLETE"):
            _emit(compaction_lineage_event(namespace, args.run_id, table, args.landing[0], args.curated, kind, now))
    result = {
        "run_id": args.run_id,
        "rows_in": rows_in,
        "rows_out": rows_out,
        "partitions": partitions,
        "file_size_gate": {k: gate[k] for k in ("file_count", "over_max", "under_target", "pass")},
        "seconds": round(time.time() - started, 2),
        "status": "ok",
    }
    print("RESULT " + json.dumps(result), flush=True)
    spark.stop()
    return 0


if __name__ == "__main__":
    sys.exit(main())
