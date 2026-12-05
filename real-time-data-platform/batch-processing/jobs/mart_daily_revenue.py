"""mart_daily_revenue on Spark: the dbt model (staging dedupe + join + group-by) over a
change log on the lake, so the output can be cross-checked row for row against dbt.

  stg_*  latest change per key (order by _lsn desc, _kafka_offset desc); deletes dropped
  mart   orders LEFT JOIN payments on order_id, grouped by (order_date UTC, currency)

Usage: mart_daily_revenue.py --raw s3a://rtdp-lake/scale/raw --out s3a://rtdp-lake/scale/marts/mart_daily_revenue_spark
       [--label NAME]   (prints a RESULT json line with runtime and stage timings)
"""
from __future__ import annotations

import argparse
import json
import time

from pyspark.sql import SparkSession, Window
from pyspark.sql import functions as F


def latest(df, key: str):
    w = Window.partitionBy(key).orderBy(F.col("_lsn").desc_nulls_last(), F.col("_kafka_offset").desc())
    return df.withColumn("_rn", F.row_number().over(w)).where("_rn = 1 and _op <> 'd'").drop("_rn")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--raw", default="s3a://rtdp-lake/scale/raw")
    ap.add_argument("--out", default="s3a://rtdp-lake/scale/marts/mart_daily_revenue_spark")
    ap.add_argument("--label", default="run")
    a = ap.parse_args()
    spark = SparkSession.builder.appName(f"rtdp-mart-daily-revenue-{a.label}").getOrCreate()
    t0 = time.time()
    raw_o = spark.read.parquet(f"{a.raw}/orders")
    raw_p = spark.read.parquet(f"{a.raw}/payments")
    o = latest(raw_o, "order_id")
    p = latest(raw_p, "payment_id")
    j = o.alias("o").join(p.alias("p"), F.col("p.order_id") == F.col("o.order_id"), "left")
    mart = (j.groupBy(F.to_date(F.date_trunc("day", F.col("o.created_at"))).alias("order_date"),
                      F.col("o.currency").alias("currency"))
             .agg(F.count(F.lit(1)).alias("orders"),
                  F.coalesce(F.sum(F.when(F.col("p.status") == "captured", F.col("p.amount"))), F.lit(0)).alias("captured_revenue"),
                  F.coalesce(F.sum(F.when(F.col("p.status") == "refunded", F.col("p.amount"))), F.lit(0)).alias("refunded_amount"),
                  F.count(F.when(F.col("p.status") == "failed", 1)).alias("failed_payments"),
                  F.count(F.when(F.col("p.risk_score") >= 80, 1)).alias("high_risk_payments"),
                  F.round(F.avg(F.col("o.total_amount")), 2).alias("avg_order_value")))
    mart.coalesce(1).write.mode("overwrite").parquet(a.out)
    t1 = time.time()
    conf = spark.sparkContext.getConf()
    result = {
        "label": a.label,
        "runtime_seconds": round(t1 - t0, 2),
        "input_rows": {"orders": raw_o.count(), "payments": raw_p.count()},
        "mart_rows": spark.read.parquet(a.out).count(),
        "executors": conf.get("spark.executor.instances", None),
        "executor_cores": conf.get("spark.executor.cores", None),
        "executor_memory": conf.get("spark.executor.memory", None),
        "shuffle_partitions": spark.conf.get("spark.sql.shuffle.partitions"),
        "aqe": spark.conf.get("spark.sql.adaptive.enabled"),
        "coalesce_partitions": spark.conf.get("spark.sql.adaptive.coalescePartitions.enabled"),
    }
    print("RESULT " + json.dumps(result), flush=True)
    spark.stop()


if __name__ == "__main__":
    main()
