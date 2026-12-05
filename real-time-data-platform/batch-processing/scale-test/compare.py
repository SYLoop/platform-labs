"""Compare mart_daily_revenue from dbt (DuckDB warehouse) with the Spark output parquet."""
import json
import os
import sys

from dataplatform.warehouse.duck import connect

con = connect(sys.argv[1])
spark_path = os.environ.get("SPARK_MART", "s3://rtdp-lake/scale/marts/mart_daily_revenue_spark/*.parquet")
con.execute(f"create or replace temp view spark_mart as select * from read_parquet('{spark_path}')")
cols = ["orders", "captured_revenue", "refunded_amount", "failed_payments", "high_risk_payments", "avg_order_value"]
diff = con.execute(f"""
  with d as (select * from marts.mart_daily_revenue), s as (select * from spark_mart)
  select count(*) filter (where d.order_date is null) as only_spark,
         count(*) filter (where s.order_date is null) as only_dbt,
         count(*) filter (where d.order_date is not null and s.order_date is not null and ({' or '.join(f'd.{c} <> s.{c}' for c in cols)})) as differing
  from d full outer join s on d.order_date = s.order_date and d.currency = s.currency""").fetchone()
tot = {}
for name, rel in (("dbt", "marts.mart_daily_revenue"), ("spark", "spark_mart")):
    r = con.execute(f"select count(*), sum(orders), sum(captured_revenue), sum(refunded_amount), sum(failed_payments), "
                    f"sum(high_risk_payments) from {rel}").fetchone()
    tot[name] = dict(zip(["rows", "orders", "captured_revenue", "refunded_amount", "failed_payments",
                          "high_risk_payments"], [str(x) for x in r]))
print(json.dumps({"rows_only_in_spark": diff[0], "rows_only_in_dbt": diff[1], "rows_differing": diff[2],
                  "compared_columns": cols, "totals": tot,
                  "match": diff == (0, 0, 0) and tot["dbt"] == tot["spark"]}, indent=2))
