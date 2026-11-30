# Deploying media-service

## Local / single machine (development, demos)

One file, `docker-compose.yml` at the repo root:

```sh
make init-env && make up-full      # or: docker compose --profile full up -d
```

| profile | services |
|---------|----------|
| (default, core) | postgres, migrate (one-shot), prepare (one-shot: volume owner + dev TLS cert), api (+ /admin), worker, nginx (HTTP 8000, HTTPS 8443), init (one-shot demo setup) |
| `monitoring` | prometheus, alertmanager, loki, alloy (log shipper), grafana |
| `backup` | pg-backup (pg_dump every 6 h), media-backup (restic) |
| `full` | all of the above |

Startup order is enforced with healthchecks and `depends_on` (`service_healthy`,
`service_completed_successfully`); every long-running service has a healthcheck and
`restart: unless-stopped`. Data lives in named volumes (`pgdata`, `media`, `grafana`,
`prometheus`, `loki`, `backups`, `certs`, `init-state`, `work`) and survives `make down`.
Configuration is only `.env` (see `.env.example`). Podman: `make init-env` detects it and sets
`OOM_SCORE_ADJ=500` (rootless podman refuses healthcheck `exec` otherwise) and the podman API socket
for the log shipper.

## Docker Swarm (pilot production)

Target: MyRobo's ARM64 servers running Docker Swarm. Files: `deploy/stack.yml`,
`deploy/backup/`, `deploy/observability/`. Not yet exercised on a real Swarm cluster (no Swarm
available while building) — see "Needs Jaloliddin" in `docs/PROGRESS.md`.

## 1. Images (multi-arch)

CI (`.github/workflows/ci.yml`) builds `linux/amd64,linux/arm64` images on every push to main.
The stack also needs the thin postgres and nginx images:

```sh
docker buildx build --platform linux/amd64,linux/arm64 -f deploy/Dockerfile --target api    -t $REGISTRY/media-service-api:$TAG    --push .
docker buildx build --platform linux/amd64,linux/arm64 -f deploy/Dockerfile --target worker -t $REGISTRY/media-service-worker:$TAG --push .
docker buildx build --platform linux/amd64,linux/arm64 -t $REGISTRY/media-service-nginx:$TAG    --push deploy/nginx
docker buildx build --platform linux/amd64,linux/arm64 -t $REGISTRY/media-service-postgres:$TAG --push deploy/postgres
```

## 2. Node preparation

```sh
docker node update --label-add media=true    <node-with-the-media-disk>
docker node update --label-add media-db=true <postgres-node>     # may be the same node
# on the media node:
sudo mkdir -p /srv/media /srv/backups && sudo chown 10001:10001 /srv/media
```

The local-filesystem storage (ADR 0002) means api, worker and nginx must share `/srv/media`,
so they are pinned to the `media=true` node. Scale out later with SeaweedFS (roadmap).

## 3. Secrets (never in the repository)

```sh
openssl rand -hex 24 | docker secret create media_pg_password -
printf 'postgres://media:%s@postgres:5432/media?sslmode=disable' "<same password>" | docker secret create media_db_url -
openssl rand -hex 32 | docker secret create media_token_secret -
openssl rand -hex 32 | docker secret create media_secure_link_secret -
openssl rand -hex 32 | docker secret create media_webhook_key -
openssl rand -hex 24 | docker secret create media_restic_password -
```

Store copies of all of them in the password manager: backups are useless without
`media_restic_password` and `media_webhook_key` (see `deploy/backup/README.md`).

## 4. Deploy

```sh
export REGISTRY=ghcr.io/<org> TAG=<git sha> PUBLIC_BASE_URL=https://media.<domain>
docker stack deploy -c deploy/stack.yml media
docker service logs -f media_migrate        # "app: …" / "nothing to do", then it exits
curl -fsS http://<media-node>:8080/readyz
```

Put HTTPS in front of port 8080 (existing reverse proxy / Traefik, or a TLS server block in
`deploy/nginx/templates`). `PUBLIC_BASE_URL` must be the public https origin.

## 5. First tenant

```sh
docker exec -it $(docker ps -qf name=media_api) mediactl tenant create --name MyRobo --domains "myrobo.uz,*.myrobo.uz"
docker exec -it $(docker ps -qf name=media_api) mediactl apikey create --tenant <id> --name myrobo-backend
```

## Admin UI (/admin)

```sh
read -rs PW; echo "$PW" | docker exec -i $(docker ps -qf name=media_api) mediactl admin create --email ops@<domain> --name Ops
```

Sign in at `https://media.<domain>/admin/login`; the stack sets `ADMIN_REQUIRE_2FA=true`, so the
first page is the 2FA enrolment. Recovery: `mediactl admin unlock|reset-2fa|set-password --email …`.
The admin UI needs HTTPS (its cookies are `Secure`/`__Host-`). Recommended: allow `/admin` only
from the office/VPN at the TLS proxy (or an nginx `allow`/`deny` block in `media-locations.inc`).

## Resource limits (per replica)

| service | replicas | CPU limit | memory limit |
|---------|----------|-----------|--------------|
| api | 2 | 1 | 512 MiB |
| worker (ffmpeg) | 1 | 3 | 3 GiB |
| nginx | 1 | 2 | 512 MiB |
| postgres | 1 | 2 | 2 GiB |
| pg-backup / media-backup | 1 | 1 | 0.5 / 1 GiB |

Rate limits are per api replica (ADR 0009): with 2 replicas the effective per-key limit is 2×.

## Observability

The `monitoring` profile of `docker-compose.yml` + `deploy/observability/` contain Prometheus, alert
rules, Alertmanager, Loki, Alloy and Grafana with the pilot dashboard; deploy them as a
second stack on the `backend` network (scrape `api:8080` and `worker:9090`; Alloy needs the
Docker socket of each node).
