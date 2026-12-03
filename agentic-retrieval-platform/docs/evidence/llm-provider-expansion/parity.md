| provider | mode | hit@5 | MRR | grounded (proxy) | Jev g/r/c | latency ms med / p95 | tokens in/out | cost | avg words |
|---|---|---|---|---|---|---|---|---|---|
| extractive | local | 1.00 | 0.917 | 1.000 | skipped | 0.08 / 0.17 | 0/0 | $0 (no model) | 60.2 |
| bedrock | mock | 1.00 | 0.917 | 1.000 | skipped | 0.33 / 1.30 | 2407/469 | n/a (set PRICE_BEDROCK_IN/_OUT) | 60.2 |
| vertex | mock | 1.00 | 0.917 | 1.000 | skipped | 0.19 / 0.20 | 2407/469 | n/a (set PRICE_VERTEX_IN/_OUT) | 60.2 |
