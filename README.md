# media-service

Self-hosted video hosting (Vimeo-like) in Go: resumable uploads, HLS transcoding with fast
publish, signed delivery through nginx, an embeddable player with viewer watermark, signed
webhooks, metrics/QoE dashboards and backups. First client: the MyRobo LMS (via the public API).

## Quick start (local)

Requirements: Docker with Compose v2 (or rootless podman + the docker-compose plugin), make,
openssl. Everything else (Go, ffmpeg, Postgres, …) runs in containers; images are multi-arch
(amd64 + arm64).

```sh
make init-env   # once: .env with random dev secrets (never commit it)
make up-full    # everything: core + monitoring + backups (or `make up` for core only)
```

When it finishes it prints the admin URL, the API key and a demo embed URL — the one-shot
`init` service created the first admin, a "Demo" tenant, an API key and uploaded
`testdata/sample_1080p.mp4`. `make demo` prints fresh links at any time.

| what | where |
|------|-------|
| Demo video | the printed embed URL (open it in a browser) |
| Admin UI | http://localhost:8000/admin — `ADMIN_EMAIL` / `ADMIN_PASSWORD` from `.env` (Safari: https://localhost:8443/admin, self-signed cert) |
| API | http://localhost:8000/v1 with `Authorization: Bearer <API key>` |
| Grafana | http://localhost:3000 — `admin` / `GRAFANA_ADMIN_PASSWORD` from `.env` |
| Prometheus / Alertmanager | http://localhost:9091 / http://localhost:9093 |

`make down` stops everything and keeps all data; `make logs`, `make ps`; `make reset` deletes all
volumes after asking. Plain `docker compose up -d` (or `podman compose up -d`) starts the core
profile; `--profile monitoring`, `--profile backup` or `--profile full` add the rest.

Upload your own video: `MEDIA_API_KEY=<key> go run ./cmd/mediactl upload --file my.mp4`, or
drag-and-drop it in the admin UI.

## Make targets

`make up` / `up-full` / `down` / `logs` / `ps` / `demo` / `reset`, `make test` (unit; integration when `TEST_DATABASE_URL` is set), `make test-integration`
(starts Postgres), `make lint`, `make e2e` (browsers), `make loadtest` (k6), `make security`
(govulncheck + Trivy), `make migrate`, `make sqlc`, `make image`.

## Documentation

- `docs/ARCHITECTURE.md` — architecture and rules · `docs/ROADMAP.md` — phases
- `docs/PROGRESS.md` — what was built, evidence, open items ("Needs Jaloliddin"), limitations
- `docs/adr/` — design decisions · `docs/webhooks.md` · `docs/cost.md` · `docs/deploy.md`
- `deploy/backup/README.md` — backups and restore · `examples/myrobo/` — LMS integration reference
