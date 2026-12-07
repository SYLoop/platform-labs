# S-O1: PagerDuty Events API v2

Gate G-2 is closed. No PagerDuty account is configured, and no routing key is committed.

`pd-sink` accepts `POST /v2/enqueue` and returns 202 with `X-Fleetlab-Evidence: not-pagerduty`. An id stored there is not a PagerDuty incident id. Opening G-2 means pointing Alertmanager at `https://events.pagerduty.com/v2/enqueue` and mounting a routing key file that stays out of git.
