from datetime import datetime, timezone
from decimal import Decimal

import pyarrow as pa

from dataplatform.sink.lake_sink import arrow_field
from dataplatform.sink.registry import value_fields


def test_value_fields_resolves_named_reference():
    named = {"commerce.shop.orders.Value": {"type": "record", "name": "Value",
                                            "fields": [{"name": "order_id", "type": "long"}]}}
    env = {"fields": [{"name": "before", "type": ["null", "commerce.shop.orders.Value"]},
                      {"name": "after", "type": ["null", "commerce.shop.orders.Value"]}]}
    assert value_fields(env, named) == [{"name": "order_id", "type": "long"}]


def test_debezium_types_map_to_arrow():
    f, fn = arrow_field({"name": "amount", "type": {"type": "bytes", "logicalType": "decimal", "precision": 12,
                                                     "scale": 2}})
    assert f.type == pa.decimal128(12, 2) and fn(Decimal("1.50")) == Decimal("1.50")
    f, fn = arrow_field({"name": "created_at", "type": ["null", {"type": "string",
                                                                 "connect.name": "io.debezium.time.ZonedTimestamp"}]})
    assert f.type == pa.timestamp("us", tz="UTC")
    assert fn("2026-12-03T10:00:00.000000Z") == datetime(2026, 12, 3, 10, tzinfo=timezone.utc)
    f, _ = arrow_field({"name": "risk_score", "type": {"type": "int", "connect.type": "int16"}})
    assert f.type == pa.int32()
