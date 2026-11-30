# media-service

Self-hosted video hosting (Vimeo-like) in Go: resumable uploads, HLS transcoding with fast
publish, signed delivery through nginx, an embeddable player with viewer watermark, signed
webhooks, metrics/QoE dashboards and backups. First client: the MyRobo LMS (via the public API).

## Quick start (local)

Requirements: Go 1.27, Docker (or rootless podman + the docker-compose plugin), ffmpeg.

```sh
make up                      # generates deploy/.env with random dev secrets, builds, starts
curl localhost:8000/readyz   # {"postgres":"up","status":"ok"}

docker compose -f deploy/docker-compose.yml exec api mediactl tenant create --name Demo --domains localhost:8000
docker compose -f deploy/docker-compose.yml exec api mediactl apikey create --tenant <tenant-id>
export MEDIA_API_KEY=msk_...
go run ./cmd/mediactl upload --file testdata/sample_720p.mp4     # resumable upload via the API
curl -H "Authorization: Bearer $MEDIA_API_KEY" localhost:8000/v1/videos
curl -X POST -H "Authorization: Bearer $MEDIA_API_KEY" localhost:8000/v1/videos/<id>/playback-token
```

Admin UI: `echo '<password>' | docker compose -f deploy/docker-compose.yml exec -T api mediactl admin create --email you@example.uz`,
then http://localhost:8000/admin (Chrome/Firefox) or, after `make dev-tls`, https://localhost:8443/admin
(any browser). Screenshots: `docs/admin-screenshots/`.

With podman use `make DOCKER=podman …`. Observability: `make obs-up` → Grafana on
http://localhost:3000 (password in `deploy/.env`).

## Make targets

`make test` (unit; integration when `TEST_DATABASE_URL` is set), `make test-integration`
(starts Postgres), `make lint`, `make e2e` (browsers), `make loadtest` (k6), `make security`
(govulncheck + Trivy), `make migrate`, `make sqlc`, `make image`.

## Documentation

- `docs/ARCHITECTURE.md` — architecture and rules · `docs/ROADMAP.md` — phases
- `docs/PROGRESS.md` — what was built, evidence, open items ("Needs Jaloliddin"), limitations
- `docs/adr/` — design decisions · `docs/webhooks.md` · `docs/cost.md` · `docs/deploy.md`
- `deploy/backup/README.md` — backups and restore · `examples/myrobo/` — LMS integration reference
