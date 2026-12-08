"""Lake layout helpers for the reverse-ETL amendment.

The compaction writer itself is the PySpark job
`batch-processing/jobs/compact_lake.py`. This package holds the prefixes,
the mart publisher, and the DuckDB pruning check.
"""
