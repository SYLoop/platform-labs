-- Current state of shop.customers rebuilt from the CDC change log: the latest
-- change per key wins (LSN, then Kafka offset for at-least-once replays);
-- keys whose latest change is a delete are gone.
with ranked as (
    select
        *,
        row_number() over (
            partition by customer_id
            order by _lsn desc nulls last, _kafka_offset desc
        ) as _rn
    from {{ source('raw', 'customers') }}
)

select * exclude (_rn, _op, _lsn, _tx_id, _snapshot, _kafka_partition, _kafka_offset, _landed_at_ms, _source_ts_ms, date),
       to_timestamp(_source_ts_ms / 1000.0) as _source_committed_at
from ranked
where _rn = 1 and _op <> 'd'
