"""Snowflake as the mart source for reverse ETL (phase 2).

`postgres.sync_database` reads the mart through `con.execute(sql)` and the
cursor's `description` / `fetchall()`. `SnowflakeMart` gives a Snowflake
connection that shape: it lowercases column names (Snowflake returns
unquoted identifiers upper-case) so the spec's column list, the content
hash and the catalog checks are the same as on DuckDB.

The session uses the spec's service role only (RTDP_ACTIVATION, SELECT on
MARTS and nothing else) with secondary roles off, so the sync cannot read
staging or raw PII even when the login user holds more roles.
"""
from __future__ import annotations

from dataplatform.warehouse.snowflake_load import connect

ROLE_MAP = {"activation": "RTDP_ACTIVATION"}


class SnowflakeMart:
    def __init__(self, service_role: str):
        if service_role not in ROLE_MAP:
            raise ValueError(f"no Snowflake role for reverse-ETL service role {service_role!r}")
        self._con = connect(ROLE_MAP[service_role])
        self._cur = self._con.cursor()
        self._cur.execute("USE SECONDARY ROLES NONE")

    def execute(self, sql: str) -> "SnowflakeMart":
        self._cur.execute(sql)
        return self

    @property
    def description(self):
        return [(d[0].lower(),) + tuple(d[1:]) for d in self._cur.description]

    def fetchall(self):
        return self._cur.fetchall()

    def close(self) -> None:
        self._con.close()
