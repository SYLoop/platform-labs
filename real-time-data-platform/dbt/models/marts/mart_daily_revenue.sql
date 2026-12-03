-- Daily revenue and payment-risk signals per currency: the mart the read
-- API serves back to the product surface.
select
    cast(date_trunc('day', o.created_at) as date)                         as order_date,
    o.currency                                                            as currency,
    count(*)                                                              as orders,
    coalesce(sum(case when p.status = 'captured' then p.amount end), 0)  as captured_revenue,
    coalesce(sum(case when p.status = 'refunded' then p.amount end), 0)  as refunded_amount,
    count(*) filter (where p.status = 'failed')                           as failed_payments,
    count(*) filter (where p.risk_score >= 80)                            as high_risk_payments,
    round(avg(o.total_amount), 2)                                         as avg_order_value
from {{ ref('stg_orders') }} o
left join {{ ref('stg_payments') }} p on p.order_id = o.order_id
group by 1, 2
