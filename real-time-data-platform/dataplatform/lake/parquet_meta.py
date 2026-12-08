"""Read Parquet footers to show compression, dictionaries, and row groups.

Used after the compaction job so the layout rules are measured on the
files, not only set in the Spark configuration.
"""
from __future__ import annotations

from pathlib import Path

import pyarrow.parquet as pq


def column_report(path: str | Path) -> dict:
    pf = pq.ParquetFile(path)
    meta = pf.metadata
    columns = []
    names = pf.schema_arrow.names
    for i, name in enumerate(names):
        dictionaries = []
        compressed = 0
        for rg in range(meta.num_row_groups):
            col = meta.row_group(rg).column(i)
            compressed += col.total_compressed_size
            dictionaries.append(col.dictionary_page_offset is not None)
        columns.append({
            "name": name,
            "compression": str(meta.row_group(0).column(i).compression),
            "dictionary_pages": all(dictionaries) if dictionaries else False,
            "compressed_bytes": compressed,
        })
    row_group_bytes = []
    for rg in range(meta.num_row_groups):
        row_group_bytes.append(meta.row_group(rg).total_byte_size)
    return {
        "path": str(path),
        "rows": meta.num_rows,
        "row_groups": meta.num_row_groups,
        "row_group_bytes": row_group_bytes,
        "file_bytes": Path(path).stat().st_size,
        "columns": columns,
    }
