"""Kafka (Debezium CDC topics) -> parquet change log on MinIO (the lake).

Layout:  s3://<lake>/raw/<table>/date=YYYY-MM-DD/<table>-p<partition>-<first>-<last>.parquet
Each row is one change event: the table's columns (from `after`, or from
`before` for deletes) plus CDC metadata:
  _op ('r' snapshot read, 'c', 'u', 'd'), _lsn, _tx_id, _source_ts_ms
  (commit time in PostgreSQL), _kafka_partition, _kafka_offset, _landed_at_ms.

Micro-batches flush per table every FLUSH_MS (default 500 ms) or at
FLUSH_RECORDS records, then the consumer offsets are committed (at least
once; the warehouse staging layer dedupes on (key, _lsn, _kafka_offset)).
Lineage: every LINEAGE_WINDOW_S the sink reports an OpenLineage run per
table (kafka topic -> lake dataset, with column lineage and row counts).
"""
from __future__ import annotations

import io
import json
import logging
import os
import signal
import time
from datetime import datetime, timezone
from decimal import Decimal

import pyarrow as pa
import pyarrow.parquet as pq
from confluent_kafka import Consumer, KafkaError, TopicPartition
from minio import Minio

from dataplatform import lineage
from dataplatform.config import settings
from dataplatform.sink.registry import Registry, value_fields

log = logging.getLogger("lake_sink")
FLUSH_MS = int(os.environ.get("FLUSH_MS", "500"))
FLUSH_RECORDS = int(os.environ.get("FLUSH_RECORDS", "20000"))
LINEAGE_WINDOW_S = int(os.environ.get("LINEAGE_WINDOW_S", "60"))
HEALTH_FILE = os.environ.get("HEALTH_FILE", "/tmp/sink-healthy")

META = [("_op", pa.string()), ("_lsn", pa.int64()), ("_tx_id", pa.int64()), ("_source_ts_ms", pa.int64()),
        ("_snapshot", pa.bool_()), ("_kafka_partition", pa.int32()), ("_kafka_offset", pa.int64()),
        ("_landed_at_ms", pa.int64())]


def _unwrap(t):
    if isinstance(t, list):
        non_null = [x for x in t if x != "null"]
        return non_null[0] if non_null else "null"
    return t


def arrow_field(f: dict) -> tuple[pa.Field, callable]:
    """Map a Debezium Avro column to an arrow field + a value converter."""
    t = _unwrap(f["type"])
    if isinstance(t, dict):
        connect = t.get("connect.name")
        logical = t.get("logicalType")
        base = t.get("type")
        if logical == "decimal":
            p, s = int(t.get("precision", 38)), int(t.get("scale", 0))
            return pa.field(f["name"], pa.decimal128(p, s)), lambda v: v
        if connect == "io.debezium.time.ZonedTimestamp":
            return (pa.field(f["name"], pa.timestamp("us", tz="UTC")),
                    lambda v: None if v is None else datetime.fromisoformat(v.replace("Z", "+00:00")))
        if connect == "io.debezium.time.MicroTimestamp":
            return pa.field(f["name"], pa.timestamp("us")), lambda v: v
        if connect == "io.debezium.time.Date":
            return pa.field(f["name"], pa.date32()), lambda v: v
        t = base
    simple = {"long": pa.int64(), "int": pa.int32(), "string": pa.string(), "boolean": pa.bool_(),
              "double": pa.float64(), "float": pa.float32(), "bytes": pa.binary()}
    return pa.field(f["name"], simple.get(t, pa.string())), lambda v: v


class TableBuffer:
    def __init__(self, table: str):
        self.table = table
        self.rows: list[dict] = []
        self.first_at = 0.0
        self.schema_id = None
        self.fields: list[dict] = []
        self.offsets: dict[int, tuple[int, int]] = {}
        self.window_rows = 0

    def add(self, row: dict, partition: int, offset: int) -> None:
        if not self.rows:
            self.first_at = time.monotonic()
        self.rows.append(row)
        lo, _ = self.offsets.get(partition, (offset, offset))
        self.offsets[partition] = (lo, offset)

    def due(self) -> bool:
        return bool(self.rows) and (len(self.rows) >= FLUSH_RECORDS
                                    or (time.monotonic() - self.first_at) * 1000 >= FLUSH_MS)


class LakeSink:
    def __init__(self):
        self.s = settings()
        self.registry = Registry(self.s.registry_url)
        self.s3 = Minio(self.s.s3_host, access_key=self.s.s3_access_key, secret_key=self.s.s3_secret_key,
                        secure=self.s.s3_secure)
        self.topics = {self.s.topic(t): t for t in self.s.tables}
        self.buffers = {t: TableBuffer(t) for t in self.s.tables}
        self.consumer = Consumer({
            "bootstrap.servers": self.s.kafka_bootstrap,
            "group.id": os.environ.get("SINK_GROUP", "rtdp-lake-sink"),
            "enable.auto.commit": False,
            "auto.offset.reset": "earliest",
            "fetch.wait.max.ms": 50,
            # Debezium creates the topics after the sink may have subscribed:
            # pick them up within seconds instead of the 5 min default.
            "topic.metadata.refresh.interval.ms": 5000,
            "session.timeout.ms": 30000,
        })
        self.running = True
        self.window_start = time.time()
        self.window_run = {t: lineage.new_run_id() for t in self.s.tables}

    def _row(self, value: dict, envelope_schema: dict, buf: TableBuffer, msg) -> dict:
        if not buf.fields:
            schema, named = envelope_schema
            buf.fields = value_fields(schema, named)
        op = value["op"]
        data = value["before"] if op == "d" else value["after"]
        src = value["source"]
        row = dict(data or {})
        row.update({"_op": op, "_lsn": src.get("lsn"), "_tx_id": src.get("txId"),
                    "_source_ts_ms": src.get("ts_ms"), "_snapshot": src.get("snapshot") not in (None, "false"),
                    "_kafka_partition": msg.partition(), "_kafka_offset": msg.offset()})
        return row

    def flush(self, buf: TableBuffer) -> None:
        if not buf.rows:
            return
        landed = int(time.time() * 1000)
        conv = [arrow_field(f) for f in buf.fields]
        cols = {}
        for field, fn in conv:
            cols[field.name] = pa.array([fn(r.get(field.name)) for r in buf.rows], type=field.type)
        for name, typ in META:
            if name == "_landed_at_ms":
                cols[name] = pa.array([landed] * len(buf.rows), type=typ)
            else:
                cols[name] = pa.array([r.get(name) for r in buf.rows], type=typ)
        table = pa.table(cols)
        sink = io.BytesIO()
        pq.write_table(table, sink, compression="zstd")
        data = sink.getvalue()
        day = datetime.now(timezone.utc).strftime("%Y-%m-%d")
        parts = "-".join(f"p{p}-{lo}-{hi}" for p, (lo, hi) in sorted(buf.offsets.items()))
        key = f"raw/{buf.table}/date={day}/{buf.table}-{parts}.parquet"
        self.s3.put_object(self.s.lake_bucket, key, io.BytesIO(data), len(data),
                           content_type="application/vnd.apache.parquet")
        topic = self.s.topic(buf.table)
        self.consumer.commit(offsets=[TopicPartition(topic, p, hi + 1) for p, (_, hi) in buf.offsets.items()],
                             asynchronous=False)
        lag = [landed - r["_source_ts_ms"] for r in buf.rows if r.get("_source_ts_ms") and not r["_snapshot"]]
        log.info(json.dumps({"event": "flush", "table": buf.table, "rows": len(buf.rows), "bytes": len(data),
                             "key": key, "commit_to_land_ms_max": max(lag) if lag else None}))
        buf.window_rows += len(buf.rows)
        buf.rows, buf.offsets = [], {}
        _touch(HEALTH_FILE)

    def report_lineage(self, final: bool = False) -> None:
        now = time.time()
        if not final and now - self.window_start < LINEAGE_WINDOW_S:
            return
        for table, buf in self.buffers.items():
            if not buf.fields:
                continue
            try:
                lineage.emit_sink_window(self.s, table, buf.fields, self.window_run[table], self.window_start, now,
                                         buf.window_rows)
            except Exception as exc:  # noqa: BLE001 - lineage must never stop the data path
                log.warning("lineage emit failed: %s", exc)
            buf.window_rows = 0
            self.window_run[table] = lineage.new_run_id()
        self.window_start = now

    def run(self) -> None:
        self.consumer.subscribe(list(self.topics))
        log.info("subscribed to %s", ", ".join(self.topics))
        _touch(HEALTH_FILE)
        while self.running:
            msgs = self.consumer.consume(num_messages=5000, timeout=0.05)
            for msg in msgs:
                if msg.error():
                    if msg.error().code() != KafkaError._PARTITION_EOF:
                        log.error("kafka error: %s", msg.error())
                    continue
                table = self.topics[msg.topic()]
                value, schema = self.registry.decode(msg.value())
                if value is None:  # tombstone (disabled in the connector, kept for safety)
                    continue
                buf = self.buffers[table]
                buf.add(self._row(value, schema, buf, msg), msg.partition(), msg.offset())
            for buf in self.buffers.values():
                if buf.due():
                    self.flush(buf)
            if not msgs:
                _touch(HEALTH_FILE)
            self.report_lineage()
        for buf in self.buffers.values():
            self.flush(buf)
        self.report_lineage(final=True)
        self.consumer.close()

    def stop(self, *_):
        self.running = False


def _touch(path: str) -> None:
    try:
        with open(path, "w") as f:
            f.write(str(time.time()))
    except OSError:
        pass


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(name)s %(levelname)s %(message)s")
    sink = LakeSink()
    signal.signal(signal.SIGTERM, sink.stop)
    signal.signal(signal.SIGINT, sink.stop)
    sink.run()


if __name__ == "__main__":
    main()
