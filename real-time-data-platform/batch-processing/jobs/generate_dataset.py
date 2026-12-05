"""Seeded, reproducible synthetic commerce change log for the Spark scale test.

Writes the same shape the CDC lake sink lands (s3://rtdp-lake/raw/<table>/date=D/*.parquet,
including the _op/_lsn/_kafka_offset change-log columns) under a separate prefix, so the
dbt project can be pointed at it unchanged (LAKE_RAW_PREFIX=scale/raw).

Every column is a pure function of (row id, seed) via xxhash64, so the dataset is
identical regardless of executor count or partitioning.

  orders     N snapshot rows ('r') + 20% status updates ('u') + 1% deletes ('d')
  payments   one per order ('r') + 10% status updates ('u')
  customers  N / 20 snapshot rows

Usage: generate_dataset.py --orders 20000000 --seed 20261205 --out s3a://rtdp-lake/scale/raw
"""
from __future__ import annotations

import argparse
import json
import time

from pyspark.sql import SparkSession
from pyspark.sql import functions as F

START = 1788220800  # 2026-09-01T00:00:00Z
SPAN = 90 * 86400


def h(seed: int, *cols, salt: str = ""):
    return F.abs(F.xxhash64(*cols, F.lit(seed), F.lit(salt)))


def pick(values: list[str], hv):
    arr = F.array(*[F.lit(v) for v in values])
    return F.element_at(arr, (F.pmod(hv, F.lit(len(values))) + 1).cast("int"))


def changelog(df, key: str, op: str, lsn_base: int):
    return (df.withColumn("_op", F.lit(op))
              .withColumn("_lsn", F.col(key) * 10 + F.lit(lsn_base))
              .withColumn("_tx_id", F.col(key) % 100000 + lsn_base)
              .withColumn("_source_ts_ms", (F.unix_timestamp("updated_at") * 1000).cast("long"))
              .withColumn("_snapshot", F.lit(op == "r"))
              .withColumn("_kafka_partition", F.lit(0))
              .withColumn("_kafka_offset", F.col(key) * 10 + F.lit(lsn_base))
              .withColumn("_landed_at_ms", F.col("_source_ts_ms") + 1000)
              .withColumn("date", F.date_format(F.col("created_at"), "yyyy-MM-dd")))


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--orders", type=int, default=20_000_000)
    ap.add_argument("--seed", type=int, default=20261205)
    ap.add_argument("--out", default="s3a://rtdp-lake/scale/raw")
    ap.add_argument("--files-per-table", type=int, default=64)
    a = ap.parse_args()
    spark = SparkSession.builder.appName("rtdp-scale-generate").getOrCreate()
    seed, n = a.seed, a.orders
    t0 = time.time()

    customers_n = max(1, n // 20)
    cust = (spark.range(1, customers_n + 1).withColumnRenamed("id", "customer_id")
            .withColumn("email", F.concat(F.lit("customer"), F.col("customer_id"), F.lit("@example.com")))
            .withColumn("full_name", F.concat(F.lit("Customer "), F.col("customer_id")))
            .withColumn("phone", F.lit(None).cast("string"))
            .withColumn("country", pick(["CA", "US", "GB", "DE", "FR"], h(seed, "customer_id", salt="country")))
            .withColumn("segment", pick(["consumer", "smb", "enterprise"], h(seed, "customer_id", salt="seg")))
            .withColumn("created_at", F.timestamp_seconds(F.lit(START) + F.pmod(h(seed, "customer_id", salt="t"), F.lit(SPAN))))
            .withColumn("updated_at", F.col("created_at")))
    cust = changelog(cust, "customer_id", "r", 1)

    base = spark.range(1, n + 1).withColumnRenamed("id", "order_id")
    orders = (base
              .withColumn("customer_id", F.pmod(h(seed, "order_id", salt="cust"), F.lit(customers_n)) + 1)
              .withColumn("status", pick(["placed", "paid", "paid", "paid", "shipped", "cancelled"], h(seed, "order_id", salt="st")))
              .withColumn("currency", pick(["CAD", "USD", "GBP", "EUR"], h(seed, "order_id", salt="cur")))
              .withColumn("total_amount", ((F.pmod(h(seed, "order_id", salt="amt"), F.lit(99_900)) + 100) / 100).cast("decimal(12,2)"))
              .withColumn("created_at", F.timestamp_seconds(F.lit(START) + F.pmod(h(seed, "order_id", salt="t"), F.lit(SPAN))))
              .withColumn("updated_at", F.col("created_at")))
    o_snap = changelog(orders, "order_id", "r", 1)
    o_upd = changelog(orders.where(F.pmod(h(seed, "order_id", salt="u"), F.lit(100)) < 20)
                      .withColumn("status", pick(["shipped", "refunded", "cancelled"], h(seed, "order_id", salt="st2")))
                      .withColumn("updated_at", F.col("created_at") + F.expr("INTERVAL 2 HOURS")), "order_id", "u", 5)
    o_del = changelog(orders.where(F.pmod(h(seed, "order_id", salt="d"), F.lit(100)) < 1)
                      .withColumn("updated_at", F.col("created_at") + F.expr("INTERVAL 3 HOURS")), "order_id", "d", 8)
    orders_cl = o_snap.unionByName(o_upd).unionByName(o_del)

    pay = (base.withColumnRenamed("order_id", "payment_id").withColumn("order_id", F.col("payment_id"))
           .withColumn("method", pick(["card", "card", "bank_transfer", "wallet"], h(seed, "payment_id", salt="m")))
           .withColumn("card_last4", F.when(F.col("method") == "card",
                                            F.lpad((F.pmod(h(seed, "payment_id", salt="c4"), F.lit(10000))).cast("string"), 4, "0")))
           .withColumn("amount", ((F.pmod(h(seed, "payment_id", salt="amt"), F.lit(99_900)) + 100) / 100).cast("decimal(12,2)"))
           .withColumn("status", pick(["captured"] * 17 + ["failed", "failed", "refunded"], h(seed, "payment_id", salt="ps")))
           .withColumn("risk_score", F.pmod(h(seed, "payment_id", salt="risk"), F.lit(100)).cast("int"))
           .withColumn("created_at", F.timestamp_seconds(F.lit(START) + F.pmod(h(seed, "payment_id", salt="t"), F.lit(SPAN))))
           .withColumn("updated_at", F.col("created_at")))
    p_snap = changelog(pay, "payment_id", "r", 1)
    p_upd = changelog(pay.where(F.pmod(h(seed, "payment_id", salt="pu"), F.lit(100)) < 10)
                      .withColumn("status", pick(["captured", "refunded"], h(seed, "payment_id", salt="ps2")))
                      .withColumn("updated_at", F.col("created_at") + F.expr("INTERVAL 1 HOURS")), "payment_id", "u", 5)
    pay_cl = p_snap.unionByName(p_upd)

    counts = {}
    for name, df in (("customers", cust), ("orders", orders_cl), ("payments", pay_cl)):
        (df.repartition(a.files_per_table, "date").write.mode("overwrite").partitionBy("date")
           .option("compression", "zstd").parquet(f"{a.out}/{name}"))
        counts[name] = spark.read.parquet(f"{a.out}/{name}").count()
    print("DATASET " + json.dumps({"seed": seed, "orders_base": n, "rows": counts,
                                   "total_rows": sum(counts.values()), "seconds": round(time.time() - t0, 1),
                                   "out": a.out}), flush=True)
    spark.stop()


if __name__ == "__main__":
    main()
