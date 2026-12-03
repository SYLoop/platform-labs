-- The mart's captured revenue equals the captured payments in staging
-- (to the cent). Returns a row only on mismatch.
with mart as (select sum(captured_revenue) as v from {{ ref('mart_daily_revenue') }}),
     src  as (select coalesce(sum(amount), 0) as v from {{ ref('stg_payments') }} where status = 'captured')
select mart.v as mart_total, src.v as staging_total
from mart, src
where abs(mart.v - src.v) > 0.005
