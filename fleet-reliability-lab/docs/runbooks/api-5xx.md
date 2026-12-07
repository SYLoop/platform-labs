# API 5xx

Symptom: `fleet-api-availability` burns. The good selector is `status_code!~"5.."`. A 4xx is good.

Check `GET /readyz`. A 5xx from `POST /v1/devices/{id}/commands` means the command sink failed. The command body is still `command-v1`. Gate G-1 is closed, so the sink is NATS or the local fake, not Pub/Sub.
