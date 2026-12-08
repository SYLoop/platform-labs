"""Physical lake prefixes. The standard is lake/LAKE-LAYOUT.md.

Erasure and the compaction schedule both import these strings so a new
prefix cannot appear in only one of them.
"""
from __future__ import annotations

# CDC landing written by the existing sink. Not moved by this amendment.
LANDING_CDC = "raw/{table}/"
# Hive-style landing (table, date, hour).
LANDING_HIVE = "landing/table={table}/"
# Business-date current state written by lake_ingest.curate.
CURATED_CURRENT = "curated/{table}/"
# Compacted Parquet written by compact_lake.py.
CURATED_COMPACT = "curated/table={table}/"
MARTS = "marts/"
MANIFESTS = "curated/_manifests/"

TARGET_MIN_BYTES = 128 * 1024 * 1024
TARGET_MAX_BYTES = 256 * 1024 * 1024
ROW_GROUP_BYTES = 128 * 1024 * 1024


def erasure_prefixes(table: str) -> list[str]:
    """Every object prefix a subject erasure has to scan for one source table."""
    return [
        LANDING_CDC.format(table=table),
        LANDING_HIVE.format(table=table),
        CURATED_CURRENT.format(table=table),
        CURATED_COMPACT.format(table=table),
        MARTS,
    ]
