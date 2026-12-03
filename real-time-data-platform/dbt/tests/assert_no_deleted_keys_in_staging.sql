-- A key whose latest change in the lake is a delete must not appear in staging.
with last_change as (
    select order_id, _op,
           row_number() over (partition by order_id order by _lsn desc nulls last, _kafka_offset desc) as rn
    from {{ source('raw', 'orders') }}
)
select s.order_id
from {{ ref('stg_orders') }} s
join last_change l on l.order_id = s.order_id and l.rn = 1
where l._op = 'd'
