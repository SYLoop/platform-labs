# shared-services

Shared infrastructure for every side project, run once per host. Project
stacks never define their own Postgres/Redis/MinIO; they join the shared
Docker network and reach these services by name.

## Services

| Service  | Image                    | Name on shared-net | Host ports (defaults) |
|----------|--------------------------|--------------------|-----------------------|
| Postgres | pgvector/pgvector:pg16   | `postgres`         | 5432                  |
| Redis    | redis:7-alpine           | `redis`            | 6379                  |
| MinIO    | minio/minio              | `minio`            | 9000 (S3), 9001 (console) |
| Traefik  | traefik:v3               | `traefik`          | 80                    |

Traefik uses the Docker provider with `exposedbydefault=false`: a
container is only routed when it carries `traefik.enable=true` labels.
The dashboard is off by default.

## Start

```sh
docker network create shared-net   # once per host
cp .env.example .env               # then change the passwords
docker compose up -d
```

## On the server

This compose file is the local/dev path. On the server, these same
services run under k3s, deployed by Argo CD from the GitOps repo
(pull-based: GitHub push -> Actions build -> GHCR -> Argo CD sync; no
server credentials in GitHub). The service names (`postgres`, `redis`,
`minio`) stay the same, so project configuration does not change
between local and server, only the orchestrator does.

Multi-server note: there are two VPS servers (an agent box and the
side-project box), and the shared services may live on one box while
being consumed from the other. Cross-server access goes over the
Tailscale (WireGuard) mesh using the peer's tailnet address; the
databases are never exposed on public ports. See `../infra/README.md`
for the full design.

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
