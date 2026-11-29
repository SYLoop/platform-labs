# shared-services

Shared infrastructure for every side project, run once per host. Project
stacks never define their own Postgres/Redis/MinIO; they join the shared
Docker network and reach these services by name.

## Services

| Service  | Image                    | Name on shared-net | Host ports (loopback, defaults) | Limits |
|----------|--------------------------|--------------------|---------------------------------|--------|
| Postgres | pgvector/pgvector:pg16   | `postgres`         | 5432                            | 1 CPU, 1 GiB |
| Redis    | redis:7-alpine           | `redis`            | 6379                            | 0.5 CPU, 256 MiB |
| MinIO    | chainguard/minio         | `minio`            | 9000 (S3), 9001 (console)       | 0.5 CPU, 512 MiB |
| Traefik  | traefik:v3               | `traefik`          | 80                              | 0.25 CPU, 128 MiB |

Traefik uses the Docker provider with `exposedbydefault=false`: a
container is only routed when it carries `traefik.enable=true` labels.
The dashboard is off by default.

## Start

```sh
docker network create shared-net   # once per host
cp .env.example .env               # then change the passwords
docker compose up -d
```

Ansible (`infra/ansible`, side-project hosts) and the local script
(`infra/local/shared-services.sh`) start this stack the same way;
nothing duplicates it per project.

## Kubernetes consumers

Workloads in a cluster consume this same stack over the network; the
services are never re-deployed inside the cluster per project. Add
`docker-compose.cluster-bridge.yml` with `CLUSTER_BRIDGE_ADDR` set to
one host-internal address the pods can reach, and the project's deploy
target points the in-cluster `postgres` bridge (a small forwarder) at it:

| Deploy target | Cluster shape | `CLUSTER_BRIDGE_ADDR` |
|---|---|---|
| `k3s-host` | k3s installed on this host | `10.42.0.1` (k3s `cni0`) |
| `k3s-in-docker` | k3s node as a Docker container (local verification) | `172.17.0.1` (Docker default-bridge gateway) |

Either way the project sees a Service named `postgres` and its
configuration does not change between targets.

## How a project stack joins

In the project's own `docker-compose.yml`:

```yaml
services:
  api:
    environment:
      DATABASE_URL: postgresql://platform:<password>@postgres:5432/agentic_retrieval
      REDIS_URL: redis://redis:6379/0
    networks:
      - shared-net

networks:
  shared-net:
    external: true
```

Notes:

- Cross-project `depends_on` does not work; start shared-services first.
  Applications should retry/wait on their dependencies at boot.
- Data survives in the named volumes `pgdata`, `redisdata`, `miniodata`.
- The default passwords in `.env.example` are for local development
  only. On the VPS, set real values in `.env` (never commit it).
