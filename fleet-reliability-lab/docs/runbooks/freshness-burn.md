# Freshness burn

Symptom: `ErrorBudgetBurn` with `slo=device-freshness`.

The 7d 14× page is `short=1m`, `long=15m`, `severity=critical`. A 20% stale ratio against a 1% budget is a 20× burn. The promtool drill is `tests/promtool/freshness_burn.test.yml`. Until gate G-2 opens, Alertmanager posts to `pd-sink`, and the response header `X-Fleetlab-Evidence: not-pagerduty` means it is not a PagerDuty incident.
