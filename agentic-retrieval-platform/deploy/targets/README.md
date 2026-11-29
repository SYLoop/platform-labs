# Agentic Retrieval Platform deploy targets

`../k8s/` is the target-agnostic base (Deployment, Service, seed
Job, image tag). A target adds only what differs between hosts: where
the **shared services** (one PostgreSQL 16 + pgvector stack for every
project, `shared-services/`) are reachable from inside the cluster.
The base runs a `postgres` Service in front of a tiny TCP forwarder
(`../k8s/shared-services-bridge.yaml`, socat, 10m CPU / 16Mi); each
target only sets the forwarder's upstream address (ConfigMap
`shared-services-bridge`, key `POSTGRES_HOST`). The workload always
connects to `postgres:5432` and never runs a database of its own. The
shared stack publishes Postgres on that address via
`shared-services/docker-compose.cluster-bridge.yml` (`CLUSTER_BRIDGE_ADDR`).

A forwarder rather than a selectorless Service + EndpointSlice: Argo CD
excludes Endpoints/EndpointSlice from management by default, so an
EndpointSlice kept in git is never applied (found during local
verification).

| Target | Cluster shape | Shared-services address |
|---|---|---|
| `k3s-host` | k3s installed on the same host that runs the shared-services Docker stack (the original single-server layout) | `10.42.0.1` — the k3s `cni0` bridge |
| `k3s-in-docker` | k3s node running as a Docker container on the default bridge (local verification, `infra/local/`) | `172.17.0.1` — the Docker default-bridge gateway |

Argo CD picks the target from the cluster registration, not from this
directory: the `agentic-retrieval-platform` ApplicationSet (`infra/argocd/agentic-retrieval-platform/`) renders
one Application per cluster labelled
`platform-labs.dev/agentic-retrieval-platform-target=<target>` and points it at
`targets/<target>`. A new server gets a new label value (and, if its
layout differs, a new directory here); nothing else changes.
