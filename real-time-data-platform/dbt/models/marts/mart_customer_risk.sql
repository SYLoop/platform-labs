-- Per-customer spend and payment-risk flag. Carries PII (email, name,
-- phone): every read outside the admin role goes through the governed
-- views generated from catalog/classification.yaml.
with pay as (
    select
        o.customer_id,
        count(*)                                                        as lifetime_orders,
        coalesce(sum(case when p.status = 'captured' then p.amount end), 0) as lifetime_captured,
        count(*) filter (where p.status = 'failed')                     as failed_payments,
        coalesce(max(p.risk_score), 0)                                  as max_risk_score
    from {{ ref('stg_orders') }} o
    left join {{ ref('stg_payments') }} p on p.order_id = o.order_id
    group by 1
)

select
    c.customer_id,
    c.email,
    c.full_name,
    c.phone,
    c.country,
    c.segment,
    c.updated_at,
    coalesce(pay.lifetime_orders, 0)    as lifetime_orders,
    coalesce(pay.lifetime_captured, 0)  as lifetime_captured,
    coalesce(pay.failed_payments, 0)    as failed_payments,
    coalesce(pay.max_risk_score, 0)     as max_risk_score,
    case
        when coalesce(pay.failed_payments, 0) >= 3 or coalesce(pay.max_risk_score, 0) >= 90 then 'high'
        when coalesce(pay.failed_payments, 0) >= 1 or coalesce(pay.max_risk_score, 0) >= 70 then 'watch'
        else 'none'
    end                                 as risk_flag
from {{ ref('stg_customers') }} c
left join pay on pay.customer_id = c.customer_id
