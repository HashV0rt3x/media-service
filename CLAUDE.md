# CLAUDE.md — media-service

## What this project is
A self-hosted, Vimeo-like video hosting service written in Go.
Goals, in priority order: **secure, fast, easy to use**.
First customer (pilot): the MyRobo LMS (myrobo.uz). MyRobo is a *client of this service via its public API* — never couple MyRobo-specific logic into this codebase.

## Architecture (MVP)
- `cmd/api` — HTTP API (REST, JSON), resumable uploads (tusd v2 used as a Go library), playback-token issuing, embed player page, webhooks.
- `cmd/worker` — transcoding worker: validates input with `ffprobe`, transcodes with `ffmpeg`, writes HLS output via the Storage interface.
- PostgreSQL — the only stateful dependency in the MVP. Job queue is Postgres-backed (River) behind a `Queue` interface.
- Storage — `internal/storage.Storage` interface. MVP implementation: local filesystem. Later: SeaweedFS (S3 API). No code outside `internal/storage` may touch the filesystem paths of media directly.
- Delivery — nginx serves HLS files straight from disk and validates signed URLs with the `secure_link` module. Go never streams video bytes in production.
- Player — a small embed page built on hls.js, served at `/embed/{videoID}`.

## Repository layout
```
cmd/api/            main for the API server
cmd/worker/         main for the transcoding worker
internal/config/    env-based config (no config files with secrets)
internal/db/        sqlc-generated queries + migrations (goose)
internal/storage/   Storage interface + localfs implementation
internal/queue/     Queue interface + River implementation
internal/video/     video domain: states, service layer
internal/transcode/ ffprobe/ffmpeg wrappers, encoding ladder
internal/auth/      API keys (tenants), playback tokens, signed URLs
internal/webhook/   outgoing HMAC-signed webhooks
internal/httpapi/   handlers, middleware, routing (chi)
web/embed/          embed player (hls.js) static assets
deploy/             Dockerfiles, docker-compose (dev), Swarm stack, nginx config
docs/               ROADMAP.md, ADRs
```

## Video lifecycle (state machine)
`created → uploading → uploaded → processing → ready | failed`
- State changes only go through `internal/video` service methods; every transition is validated.
- "Fast publish": after the 360p rendition is ready, the video becomes playable (`ready` with `partial=true`); higher renditions are added to the master playlist when done.

## Encoding defaults
- HLS with fMP4 (CMAF) segments, 4-second segments, H.264 + AAC.
- Ladder: 360p, 720p, 1080p (never upscale above the source resolution).
- Also produce: poster thumbnail, duration and source metadata from `ffprobe`.

## Security rules (non-negotiable)
- API keys are stored hashed (never plaintext); compare in constant time.
- Playback URLs are signed and short-lived; the token lives in the URL *path* so relative segment URLs in playlists inherit it.
- Embed is restricted to each tenant's allowed domains (`Content-Security-Policy: frame-ancestors`).
- Validate every upload with `ffprobe` before transcoding; enforce max file size and max duration per tenant.
- `ffmpeg` runs as a non-root user with CPU/memory limits; never pass user input into shell strings — use `exec.Command` with argument slices.
- Outgoing webhooks are HMAC-SHA256 signed with a per-tenant secret.
- No secrets in the repo; config comes from environment variables.

## Coding conventions
- Latest stable Go. Standard library first; approved deps: chi, pgx, sqlc, goose, River, tusd v2, prometheus client_golang.
- Logging: `log/slog`, JSON in production. Every request and job carries a request/job ID.
- Errors: wrap with `fmt.Errorf("...: %w", err)`; no panics in request paths.
- Context: every I/O function takes `context.Context` as the first argument.
- Interfaces are defined where they are consumed, kept small.
- Metrics: expose Prometheus metrics at `/metrics` on both api and worker.

## Uzbek text
- Uzbek Latin has two apostrophe letters, and both are correct: oʻ and gʻ take U+02BB (ʻ), the tutuq belgisi takes U+02BC (ʼ) — maʼlumot, taʼlim, eʼlon, and before a suffix on a foreign word (Webhookʼlar, iPhoneʼda). Never "fix" U+02BC into U+02BB, or either into `'` or `’`.
- From Phase 19 on, the admin strings (`internal/admin/i18n*.go`) follow this, and `TestUzbekApostrophes` (`internal/admin/i18n_test.go`) checks them.

## Testing
- Unit tests next to code (`_test.go`), table-driven.
- Integration tests use a real Postgres (docker-compose) and small sample videos in `testdata/`.
- `make test` must pass before any commit. `make lint` runs `go vet` and `golangci-lint`.

## Build & deploy
- Multi-arch images (amd64 + arm64): the MyRobo servers are ARM64 and run Docker Swarm.
- `docker-compose.yml` (repo root) for local dev — profiles core/monitoring/backup/full; `deploy/stack.yml` for Swarm.

## How to work in this repo
- Follow `docs/ROADMAP.md` phase by phase. Do not start a phase before the previous one's "Done when" criteria pass.
- Before writing code for a phase, propose a short plan and wait for approval.
- Keep changes small; one logical change per commit.
- Do not add Co-Authored-By or other AI attribution trailers to commits.
