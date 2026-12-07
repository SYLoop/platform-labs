# S-P1: pyrra generate at 7d

`pyrra` v0.10.2 `generate` on `device-freshness` (window 7d) produced `ErrorBudgetBurn` labels:

| factor | severity | long | short | for |
|---|---|---|---|---|
| 14× | critical | 15m | 1m | 1m0s |
| 7× | critical | 1h30m | 8m | 4m0s |
| 2× | warning | 6h | 30m | 15m0s |
| 1× | warning | 1d | 1h30m | 45m0s |

The design table had the 1× short window as 2h. The generated rule says 1h30m. The 28d `fleet-api-availability` rules match the design table (1h/5m, 6h/30m, 1d/2h, 4d/6h).

Latency totals are the histogram `_count` series. Pyrra warns and duplicates rules if the total is the `le="+Inf"` bucket.
