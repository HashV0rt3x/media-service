# PROGRESS — media-service

> Source of truth for the autonomous roadmap run. If a session restarts, read this file first
> and resume from **Current phase**.

## Status

- **Current phase:** 5 — Delivery & player
- **Branch:** `feat/roadmap` (branched from `main`, which holds only docs/ARCHITECTURE.md + ROADMAP)

| Phase | Title | Status |
|------:|-------|--------|
| 0 | Preparation (toolchain) | done (see below) |
| 1 | Project skeleton | done (CI run pending GitHub) |
| 2 | Database & storage | done |
| 3 | Tenants, API keys, uploads | done |
| 4 | Transcoding worker | done |
| 5 | Delivery & player | in progress |
| 6 | Webhooks | todo |
| 7 | MyRobo integration (examples only) | todo |
| 8 | Observability & pilot metrics | todo |
| 9 | Hardening | todo |

## Environment (Phase 0)

The machine had no Go/Docker. Installed at user level (no sudo):

- Go 1.27.4 → `~/.local/go` (sha256 verified against go.dev JSON)
- `golangci-lint` v2.15.0, `sqlc` v1.31.1, `goose` v3.30.2, `govulncheck` → `~/go/bin`
- Docker is not installed; **podman 6.2 (rootless)** is used instead, with the official
  `docker-compose` v5.8.1 CLI plugin (`~/.docker/cli-plugins`, sha256 verified) driving it via
  `podman compose` and the user podman socket (`systemctl --user start podman.socket`).
- FFmpeg 9.0.2 was already installed (`/usr/bin/ffmpeg`, `/usr/bin/ffprobe`).

Use `export PATH=$HOME/.local/go/bin:$HOME/go/bin:$PATH` and `make DOCKER=podman ...`.

## Needs Jaloliddin

(things only the owner can decide/provide; safe placeholders are used meanwhile)

1. **Go module path** — using `media-service`. Rename to the real GitHub path
   (e.g. `github.com/<org>/media-service`) with `go mod edit -module` + import rewrite.
2. **GitHub repo + CI** — repo is local only; `.github/workflows/ci.yml` passes `actionlint`
   and every step it runs was run locally, but it has never run on GitHub. Push the repo and
   confirm the workflow is green (needs QEMU on the runner for the arm64 image — the workflow
   sets that up).

## Decisions log

- Work happens on branch `feat/roadmap`; `main` only has the initial docs commit.
- Dev stack runs on rootless podman. `deploy/compose.podman.yml` (auto-added by the Makefile
  when `DOCKER=podman`) raises `oom_score_adj` because rootless podman otherwise refuses `exec`
  into compose-created containers, which breaks healthchecks. Bind mounts use `:z` for SELinux.
- nginx hides `/metrics`; Prometheus scrapes api/worker on the internal network.
- Images are Alpine-based (busybox `wget` for healthchecks), run as uid 10001.
- UUIDs are mapped to Go `string` in sqlc (no extra uuid dependency); nullable columns are pointers.
- Schema uses `text` + `CHECK` for statuses instead of Postgres enums (simpler migrations).
- Soft delete (`deleted_at`) for videos; media removal happens in a background purge job.
- nginx re-resolves the `api` upstream (`server api:8080 resolve`, nginx ≥1.27.3) so api restarts
  don't leave it pointing at a stale IP. See ADR 0001 (River), ADR 0002 (localfs storage).
  In dev (podman) a restarted api gets a new IP, so nginx returns 502/504 for up to ~10s
  after an api restart; in Swarm the service VIP is stable.
- Compose has a one-shot `media-init` (root) that chowns the shared media volume to uid 10001.
- Browsers upload with a per-video **upload token** (never the API key). tusd CORS stays at its
  default (any origin) because auth is a bearer token, not cookies. See ADR 0003.
- tusd is mounted with download, termination and concatenation disabled; deferred length is
  rejected (size must be known for quota checks). Upload ID is forced to the video ID.
- Host ffmpeg here is Fedora `ffmpeg-free` (no libx264): `transcode.NewTools` picks libx264
  when present (production image) and falls back to libopenh264 (local tests). See ADR 0004.
- Maintenance job (every 10 min): completes uploads stuck in `uploading` whose file is complete
  (finish hook failed) and fails uploads not completed within `UPLOAD_INCOMPLETE_TTL` (7 days).

---

## Phase 1 — Project skeleton

### Plan
- `go.mod` (module `media-service`), folder layout from docs/ARCHITECTURE.md.
- `internal/config`: env-only config with validation (secrets required, min length).
- `internal/logx`: slog JSON/text handler, request/job ID carried in context.
- `internal/httpapi`: chi router, request-ID middleware (accepts sane `X-Request-ID`
  or generates one), access log, panic recovery → 500, Prometheus HTTP metrics,
  `/healthz` (liveness), `/readyz` (pings Postgres), `/metrics`.
- `internal/db`: pgx pool constructor.
- `cmd/api`, `cmd/worker`: graceful shutdown on SIGINT/SIGTERM; worker serves
  `/healthz`, `/readyz`, `/metrics` on its own port.
- `deploy/Dockerfile` (multi-stage, multi-arch via `TARGETARCH`, non-root),
  `deploy/docker-compose.yml` (postgres, api, worker, nginx), nginx config template.
- `Makefile`: `run`, `test`, `lint`, `migrate`, `sqlc`, compose helpers.
- `.github/workflows/ci.yml`: test (with Postgres service), lint, multi-arch buildx image build.

### Done when
- `docker compose up` brings everything up, `/readyz` returns 200, CI green.

### Evidence
```
$ make test            -> ok internal/config, ok internal/httpapi
$ make lint            -> go vet clean; golangci-lint "0 issues."
$ make DOCKER=podman up
  Container media-service-postgres-1 Healthy / api-1 Healthy / worker-1 Healthy / nginx-1 Healthy
$ curl -i http://localhost:8000/readyz          (through nginx)
  HTTP/1.1 200 OK, X-Request-Id: 877e6214..., {"postgres":"up","status":"ok"}
$ podman stop media-service-postgres-1; curl http://localhost:8000/readyz
  {"postgres":"down","status":"unavailable"} -> 503   (back to 200 after start)
$ curl http://127.0.0.1:9090/readyz             (worker ops port) -> {"postgres":"up","status":"ok"}
$ curl http://localhost:8000/metrics            -> 404 (blocked at nginx); api:8080/metrics has http_requests_total
$ GOOS=linux GOARCH=arm64 go build ./cmd/...    -> ok (multi-arch Go build)
$ actionlint                                    -> ok
```
- Not verifiable locally: CI on GitHub (no remote) and the arm64 *image* build (no QEMU/binfmt
  on this host; buildx+QEMU in CI handles it). Both listed under "Needs Jaloliddin".

---

## Phase 2 — Database & storage

### Plan
- goose migration `00001_init.sql`: tenants, api_keys, videos, renditions, webhook_endpoints,
  webhook_deliveries (status `CHECK`, `partial only when ready` constraint, list index).
- River schema via `rivermigrate` in the same `mediactl migrate up`.
- sqlc (`internal/db/sqlc.yaml`) generating pgx/v5 code into `internal/db`.
- `internal/storage`: `Storage` interface + `LocalFS` (atomic put, key validation) + tests.
- `internal/video`: `CheckTransition` state machine + `Service` (all transitions go through
  `transitionTx` under `SELECT … FOR UPDATE`; webhook events and jobs are emitted inside the
  same transaction through small `Events`/`Jobs` interfaces).
- `internal/dbtest`: creates a throw-away database per test from `TEST_DATABASE_URL`.

### Done when
- Migrations work forward/backward; storage and state machine tests pass.

### Evidence
```
$ make DOCKER=podman test-integration
ok  media-service/internal/config
ok  media-service/internal/db        # TestMigrationsUpDownUp: up, up(no-op), down-all, up, down-one
ok  media-service/internal/httpapi
ok  media-service/internal/storage   # key validation (traversal etc.), atomic put, delete prefix
ok  media-service/internal/video     # 10 allowed + all 39 forbidden transitions, service lifecycle,
                                     # transactional enqueue rollback, limits/quota, pagination
$ make lint -> 0 issues
$ make DOCKER=podman up   # migrate container output:
app: 00001_init.sql
river: v1 create river migration ... river: v8 job id autoincrement
$ podman exec media-service-api-1 mediactl migrate status|down|status|up|status
applied 00001_init.sql / app: 00001_init.sql / pending 00001_init.sql / app: 00001_init.sql / applied 00001_init.sql
```

---

## Phase 3 — Tenants, API keys, uploads

### Plan
- `internal/auth`: API key generation/parse/hash + DB authenticator (constant-time), HMAC
  token signer (upload/embed kinds).
- `internal/tenant`: embed-domain normalisation (strict, CSP-safe).
- `internal/queue`: River job args (transcode, purge, webhook) + insert-only client.
- `internal/httpapi`: `requireAPIKey`, `POST/GET/LIST/DELETE /v1/videos`, tusd v2 library
  handler at `/v1/uploads/` with `PreUploadCreateCallback` (auth scope, size/quota via
  `video.BeginUpload`, ID = video ID) and `PreFinishResponseCallback` (`CompleteUpload` →
  `uploaded` + transcode job in one tx).
- `mediactl tenant …`, `mediactl apikey …`, `mediactl upload …` (resumable client, can simulate
  a dropped connection with `--stop-after-bytes`).

### Done when
- A 1 GB file uploads, is interrupted mid-way and resumed; a wrong key gets 401.

### Evidence
Unit/integration (`make DOCKER=podman test-integration`, all ok; `make lint` 0 issues):
- `TestAuthFailures`: no key / garbage / unknown well-formed key / tampered / revoked / token-as-key → 401 (+ `WWW-Authenticate`), tus without auth → 401.
- `TestUploadInterruptResume`: 8 MiB upload, PATCH aborted mid-body, HEAD shows partial offset,
  other tenant gets 404 on HEAD and GET, resume completes, bytes identical, status `uploaded`,
  exactly one `transcode` job in `river_job`.
- `TestUploadLimitsAndTokenScope`: 413 over per-file limit (declared and actual), 403 token used
  for another video, 404 cross-video HEAD, 400 unknown JSON field, list pagination, delete → 404.

Against the compose stack (through nginx, 1 GiB random file, sha256 `2173f5d8…cf27`):
```
$ mediactl upload --file big.bin --stop-after-bytes 419430400        # client drops connection
upload interrupted at server offset 419430400/1073741824
$ mediactl upload --file big.bin --video 3b84bd5e-…                  # resume
upload complete: 1073741824 bytes (server offset 1073741824)
GET /v1/videos/3b84bd5e-… -> {"status":"uploaded","source_size_bytes":1073741824,...}
sha256 /data/media/uploads/3b84bd5e-… == sha256 big.bin

# server crash: curl PATCH (rate-limited), api container SIGKILLed mid-transfer
HEAD /v1/uploads/fc2c122d-… -> 200, Upload-Offset: 314572800, Upload-Length: 1073741824
$ mediactl upload --file big.bin --video fc2c122d-…  -> upload complete, status uploaded
sha256 on server == 2173f5d8…cf27 (identical)

wrong/unknown key GET /v1/videos -> 401; no key -> 401; tus POST without auth -> 401
```

---

## Phase 4 — Transcoding worker

### Plan
- `internal/transcode`: `Tools` (ffprobe/ffmpeg via `exec.CommandContext` + arg slices,
  protocol/demuxer whitelists), `Probe` + `Validate`, `PlanLadder`, `Transcode` (HLS fMP4, 4 s),
  `Poster`, `InspectRendition` (playlist sanity, bandwidth, codec string), `MasterPlaylist`.
- River workers: `TranscodeWorker` (fast publish, resumable), `PurgeWorker`,
  `MaintenanceWorker` (periodic). Worker binary wires them with queue config.
- testdata: 720p, 1080p, vertical, rotated phone `.mov`, small no-audio, corrupt, truncated,
  malicious HLS playlist.
- Integration tests with real Postgres + River + ffmpeg.

### Done when
- Every file in `testdata/` is processed correctly, the broken ones end `failed`; a killed
  worker's job is executed again.

### Evidence
Tests (`make DOCKER=podman test-integration`: all ok; `make lint`: 0 issues):
- `TestPipelineAllTestdata` (River + Postgres + ffmpeg): 5 valid samples → `ready`, expected
  rendition sets (e.g. vertical → 360/720/1080 at 360x640…1080x1920, small → single 480x270),
  poster + source info stored, events `partial_ready` then `ready`; corrupt / truncated /
  malicious playlist → `failed` "not a readable media file", single `video.failed` event.
- `TestCrashedJobIsRescued`: job row left `running` by a "dead" worker → rescued, attempt 2, `ready`.
- `TestPurgeRemovesMedia`, `TestProbeAndValidate` (incl. no internal paths in reasons),
  `TestTranscodeArgsNoShell`, `TestParseMediaPlaylist` (rejects `../` and URLs), ladder tables.

Compose stack (worker image: Alpine ffmpeg, `encoder=libx264`), all testdata uploaded via
`mediactl upload` through nginx:
```
sample_rotated_phone.mov   ready  partial=False 720x1280  poster=True
sample_vertical.mp4        ready  partial=False 1080x1920 poster=True
sample_small_noaudio.mp4   ready  partial=False 480x270   poster=True
sample_720p.mp4            ready  partial=False 1280x720  poster=True
sample_1080p.mp4           ready  partial=False 1920x1080 poster=True
truncated.mp4 / corrupt.mp4 / malicious_playlist.mp4   failed  "invalid input: not a readable media file (…)"
(earlier 1 GiB random-byte uploads also -> failed)
master.m3u8 (1080p sample): 360p avc1.4d401f / 720p avc1.640028 / 1080p avc1.64002a, + mp4a.40.2
```
Worker kill (60 s 1080p source, `TRANSCODE_TIMEOUT=2m RESCUE_STUCK_JOBS_AFTER=3m`):
```
10:22:24 attempt 1 transcode started
10:22:33 attempt 1 rendition ready 360p ; fast publish: video playable   (status ready, partial=True)
10:22:34 podman kill -s KILL media-service-worker-1      river_job 13: running, attempt 1
10:22:41 worker restarted
10:25:26 attempt 2 transcode started        (rescued by River after 3m)
10:25:44 attempt 2 rendition ready 720p     (360p skipped — already ready)
10:26:06 attempt 2 rendition ready 1080p ; transcode finished
river_job 13: completed, attempt 2 ; video ready partial=False
```
