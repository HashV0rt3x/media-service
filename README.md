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

## CI and images

`.github/workflows/ci.yml` runs on pushes to `main`, `v*` tags, pull requests and manual runs
(manual runs never push images):

1. **test** — `go vet`, `go test -race` against Postgres, golangci-lint, govulncheck;
   **gitleaks** scans the full history (reviewed false positives: `.gitleaks.toml`).
2. **build** — every image that `docker-compose.yml` builds (discovered at run time: today
   `api`, `worker`, `nginx`, `postgres`, `loki`), for `linux/amd64` and `linux/arm64`. Each image
   must pass Trivy (no *fixable* HIGH/CRITICAL vulnerabilities — unfixed ones cannot be removed
   by a rebuild and are tracked through base-image updates) and `.github/scripts/image-secret-check.sh`
   (no `.env`, dumps, private keys or backup folders in the image).
3. **push** — only on a push to `main` or of a `v*` tag: the scanned bytes are pushed by digest
   and joined into a multi-arch image `ghcr.io/hashv0rt3x/media-service/<image>`, with build
   provenance and SBOM attestations. Pull requests and manual runs build, test and scan but never
   push; pull requests never get write permissions.
4. **summary** — one table of all job results.

Tags: the deploy tags `main`, `latest` and `sha-<short>` only from a push to `main` (production
pulls `:main`); `X.Y.Z` and `X.Y` only from a push of a `vX.Y.Z` tag. Two checks hold this:
`.github/scripts/check-image-tags.sh` (workflows job) fails if a deploy tag is enabled on any other
event, and `.github/scripts/check-push-tags.sh` (push job, before anything is pushed) refuses every
computed tag the event and ref may not push. `.github/scripts/test-tag-checks.sh` tests both.
arm64 builds use QEMU unless the repository variable `ARM64_RUNNER` names a native runner
(`ubuntu-24.04-arm` is free for public repositories). Actions are pinned to commit SHAs and
kept current by Dependabot (`.github/dependabot.yml`, also Go modules). Deploying the images:
`docs/deploy.md`.

## Documentation

- `docs/ARCHITECTURE.md` — architecture and rules · `docs/ROADMAP.md` — phases
- `docs/PROGRESS.md` — what was built, evidence, open items ("Needs Jaloliddin"), limitations
- `docs/adr/` — design decisions · `docs/webhooks.md` · `docs/tracks.md` (audio languages, subtitles) · `docs/cost.md` · `docs/deploy.md`
- `deploy/backup/README.md` — backups and restore · `examples/myrobo/` — LMS integration reference

## Third-party assets

Vendored into the repository (no CDN), each with its licence next to the files:

- [htmx](https://htmx.org) 2.0.11 (0BSD) and [tus-js-client](https://github.com/tus/tus-js-client) 4.3.1 (MIT) — `web/admin/static/`
- [Lucide](https://lucide.dev) line icons 1.84.0 (ISC) — inline SVG sprite `web/admin/templates/sprite.html`
  (licence: `web/admin/static/lucide.LICENSE.txt`)
- [Inter](https://rsms.me/inter/) and [Space Grotesk](https://github.com/floriankarsten/space-grotesk) (SIL OFL 1.1) — admin UI
  fonts as woff2 subsets in `web/admin/static/fonts/` (licences: `OFL-Inter.txt`, `OFL-SpaceGrotesk.txt`)
- [hls.js](https://github.com/video-dev/hls.js) (Apache-2.0) — embed player, `web/embed/`

Regenerate the icons with `python3 -I web/admin/vendor_icons.py` and the fonts with `web/admin/vendor_fonts.py`.
