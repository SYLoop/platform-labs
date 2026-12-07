# Broker partition

Symptom: ingest freshness and latency burn while EMQX is up.

Check toxiproxy on port 1884 for a toxic between clients and EMQX. Remove the toxic. `chaosctl` must not restart a shared-services container. EMQX in this lab is a single node; do not describe a partition as a cluster failover.
