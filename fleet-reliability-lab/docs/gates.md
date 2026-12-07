# Gates

## G-1 GCP Pub/Sub

Closed. `internal/sink.PubSub` accepts `off` (default), `dry-run` (append JSON lines to a file, no network), and `fake` (memory). `live` returns `ErrGateG1` and `ingest-bridge` exits. This module does not import a GCP SDK. A live result needs a project and credentials that are not in this repo.

## G-2 PagerDuty

Closed. Alertmanager's page receiver targets `http://pd-sink:8082/v2/enqueue` and a routing key file at `/etc/alertmanager/pd-routing-key`. That file is not committed. `pd-sink` is a local Events API v2 stand-in. See `docs/spikes/S-O1.md`.
