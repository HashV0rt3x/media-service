# PROGRESS — media-service

> Source of truth for the autonomous roadmap run. If a session restarts, read this file first
> and resume from **Current phase**.

## Status

- **Current phase:** 19 (admin UI in the "Oqim" design), in progress on `feat/oqim-admin-ui`
  (plan approved 2026-12-13). Phase 18 (HLS link hardening) done 2026-12-12, Phase 17
  done 2026-12-12 (seek-bar frames moved to a future phase), Phase 16 done 2026-12-12, Phase 15
  done 2026-12-02. Phases 16–18 reach `main` together through PR #3 (2026-12-13).
- **Local stack:** `make init-env && make up-full` (root `docker-compose.yml`; the older
  `deploy/docker-compose*.yml` / `deploy/compose.*.yml` files mentioned in phase evidence below
  were replaced by it).
- **Branch:** `main`. Phases 16–18 were built on stacked branches (`feat/upload-manager-finder` →
  `feat/views-refresh` → `feat/hls-link-hardening`) and merged with PR #3; the branches are kept.

| Phase | Title | Status |
|------:|-------|--------|
| 0 | Preparation (toolchain) | done (see below) |
| 1 | Project skeleton | done (CI run pending GitHub) |
| 2 | Database & storage | done |
| 3 | Tenants, API keys, uploads | done |
| 4 | Transcoding worker | done |
| 5 | Delivery & player | done |
| 6 | Webhooks | done |
| 7 | MyRobo integration (examples only) | done (demo course; real course needs MyRobo) |
| 8 | Observability & pilot metrics | done |
| 9 | Hardening | done (Swarm deploy untested on a real cluster) |
| 10 | Admin dashboard | done |
| 11 | Pilot decision | not a code phase (owner) |
| 12 | Admin v2: design, roles, folder upload | done (2026-12-01) |
| 13 | Multi-language audio and subtitles | done (2026-12-01) |
| 14 | Kinescope-compatible API (VOD core) + importer | done (2026-12-02) |
| 15 | Customer documentation page | done (2026-12-02) |
| 16 | Persistent upload manager + Finder-style browser | done |
| 17 | Multiple views + visual refresh | done (2026-12-12; seek-bar frames moved to a future phase) |
| 18 | HLS link hardening (origin lock, short-lived links) | done (2026-12-12) |
| 19 | Admin UI in the "Oqim" design | in progress (plan approved 2026-12-13) |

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
3. **iOS Safari / real phones** — e2e uses WebKit with iPhone 15 emulation on Linux (pseudo
   fullscreen verified there). The interception of the *native* iOS fullscreen button
   (`webkitbeginfullscreen`) can only be checked on a physical iPhone — please test before the
   pilot. MyRobo pages should include `/embed/assets/embed-sdk.js` so the iPhone fullscreen
   covers the whole screen.
4. **Tenant logo** for the burned-in watermark (optional): `mediactl tenant set-watermark`.
5. **MyRobo side (Phase 7)** — I did not touch MyRobo's code. Needed from MyRobo: their
   backend stack (examples are Python stdlib + browser JS; port as needed), production domain
   for the media service, the real `MEDIA_API_KEY`/webhook secret handover, the lesson-table
   change, the CSV of existing lesson videos for `migrate_existing.py`, and choosing the first
   real pilot course. "One course fully works" was verified only with a demo course (below).
6. **Alert channel** — Alertmanager has a placeholder receiver. Choose Telegram/e-mail and provide
   the bot token / SMTP credentials (mounted as a secret file, never committed).
7. **Grafana access** — dev Grafana binds to 127.0.0.1:3000 with a generated admin password;
   decide who gets access in production (SSO/VPN).
8. **Production deployment** — `deploy/stack.yml` is validated against the compose spec but was
   never deployed (no Swarm here). Needed: registry path (`REGISTRY`), public domain + TLS for
   `PUBLIC_BASE_URL`, node labels, `/srv/media` disk, Swarm secrets (docs/deploy.md), then a
   test deploy on the MyRobo ARM64 nodes.
10. **Admin accounts** — create the real platform operators with `mediactl admin create`;
    tenant users (MyRobo staff) are invited from Users in the panel (Phase 12). Decide whether `/admin` is reachable only from an office/VPN
    IP range (recommended; do it at the TLS proxy). A QR code for 2FA enrolment was skipped (would
    need a new dependency) — say if you want it.
11. **Docker path of the root compose** — verified with rootless podman (`podman compose`).
    Docker CE (`docker-ce-cli 29.10.1`) appeared on this machine mid-session, but the user is not
    in the `docker` group (socket permission denied), so `docker compose` could not be run. To
    check: `sudo usermod -aG docker $USER`, re-login, then `make init-env && make up-full` in a
    fresh clone (`make` picks docker automatically once its daemon answers).
12. **Old dev leftovers you may delete** (not removed by me): `deploy/.env`, host directories
    `deploy/backups`, `deploy/backups-restore-drill`, `deploy/certs` (all git-ignored), and the
    volumes `media-service_grafanadata`, `media-service_promdata`, `media-service_lokidata` from the
    old observability compose (the new file uses `grafana`, `prometheus`, `loki`).
9. **Off-host backups** — set `RESTIC_REPOSITORY` to an SFTP/S3 target and copy `pg/` dumps
   off the server; decide the retention you need.
13. **Failing demo webhook** — `https://lms.example.invalid/hooks/media` on the Demo tenant (kept on
    request); it keeps ~200 retrying deliveries in the queue. **Remove before the pilot**
    (`DELETE /v1/webhooks/{id}` with the demo key).
14. **Invite delivery** — the panel shows a single-use invite link that the admin sends to the
    person (chat, e-mail by hand). Automatic invite e-mails need an SMTP decision (provider,
    sender address); say if you want them.
15. **Folder drag-and-drop on real desktops** — folder upload is verified in Chrome, Firefox and
    WebKit through the folder picker (automated). Dropping a folder from the OS file manager
    (`webkitGetAsEntry`) cannot be automated here; please drag one course folder once in Chrome,
    Firefox and Safari before the pilot.
16. **Dev data from Phase 12 tests** (dev database only): folder "Robototexnika kursi" (≈25 small
    videos), tenant "Akademiya" and 6 seed videos from the screenshot runs, and the top-level
    folder **"01-Kirish"** (3 videos) that one of my WebKit debugging probes uploaded without a
    destination — my attempt to delete it was blocked by the tool permissions, please delete it
    in Videos → 01-Kirish → Papka amallari → Papkani o'chirish (or keep it). The folder
    "Telegram Desktop" is yours (uploaded by `admin@media.local` at 10:44) and was not touched.
    Your `admin@media.local` had 2FA enabled at 09:39; the audit log shows the account itself
    turned it **off** at 11:27 (Tashkent) on 2026-12-01 — not one of my runs. Turn it on again under
    Account if that was not intended. All browser runs used temporary accounts, which are deleted.
17. **`PUBLIC_BASE_URL` in production** must be the address people open: invite links are built
    from it.
18. **Phase 13 on a real iPhone/Safari** — the player's audio and subtitle menus and the subtitles
    in the iPhone fullscreen are verified in WebKit with iPhone emulation (hls.js path). Safari's
    native HLS path (`video.audioTracks`/`textTracks`) is implemented but can only be checked on a
    real device: please open one multi-language lesson on an iPhone and an iPad once.
19. **Old videos and extra audio languages** — videos transcoded before Phase 13 keep audio inside
    each rendition; they take subtitles, but adding an audio language needs one "Qayta
    transkodlash" first (the panel and API say so). Decide whether to re-transcode the existing
    library in bulk before the pilot (all current videos are dev/test data).
20. **Dev data from Phase 13 tests**: the Demo video "Ko'p tilli dars (e2e)" (2 audio languages,
    4 subtitle tracks — handy to try the player), the folders `tillar-<browser>-…` (sidecar e2e)
    and `e2e-<browser>-…` (folder e2e re-runs). The temporary API key `e2e-multilang` is revoked.
21. **Kinescope test account (Phase 14)** — a Kinescope account or a customer's read-only API
    token, to settle the open points in `docs/kinescope-compat/contract.md` §16 and to run
    `mediactl import kinescope` against real data (until then: mock server only).
22. **Documentation page text (Phase 15)** — the Uzbek and English guides in
    `docs-site/guides/` were not written by a native speaker; please have one read the Uzbek
    text before customers see it. Parameter/field/response descriptions come from the English
    specs and are shown in English in both languages (translating them needs Uzbek fields in
    the specs — say if you want that). The docs-e2e CI job has never run on GitHub (item 2).

## Decisions log

- Work happens on branch `feat/roadmap`; `main` only has the initial docs commit. Phase 10
  (admin UI) is on `feat/admin-ui`, branched from `feat/roadmap`.
- The roadmap's former "10-bosqich" (pilot go/no-go decision, no code) was renumbered to 11 so
  the admin dashboard could be inserted as Phase 10.
- Dev stack runs on rootless podman. `deploy/compose.podman.yml` (auto-added by the Makefile
  when `DOCKER=podman`) raises `oom_score_adj` because rootless podman otherwise refuses `exec`
  into compose-created containers, which breaks healthchecks. Bind mounts use `:z` for SELinux.
- nginx hides `/metrics`; Prometheus scrapes api/worker on the internal network.
- Images are Alpine-based (busybox `wget` for healthchecks), run as uid 10001.
- UUIDs are mapped to Go `string` in sqlc (no extra uuid dependency); nullable columns are pointers.
- Schema uses `text` + `CHECK` for statuses instead of Postgres enums (simpler migrations).
- Soft delete (`deleted_at`) for videos; media removal happens in a background purge job.
- Rootless podman: containers on the compose network cannot reach a process on the host
  (`host.containers.internal` times out), so local webhook receivers run as a container on
  `media-service_default`. Not an issue in Docker/Swarm.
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

---

## Resumed run (2026-11-30, second session)

Before finishing Phase 5 two requested changes were made:
1. **Job timeouts / rescue / locking** (ADR 0006, commit "Duration-based transcode deadlines…"):
   deadline = clamp(MIN + duration × FACTOR × renditions, MIN, MAX); config refuses
   `RESCUE_STUCK_JOBS_AFTER <= TRANSCODE_TIMEOUT_MAX`; duplicate jobs for finished videos are
   no-ops; per-video Postgres advisory lock (held lock → `JobSnooze`). Tests:
   `TestTimeoutPolicy`, config cases, `TestAdvisoryLockAndDuplicateJobs`, `TestTranscodeDeadline`.
   On the stack: `transcode plan renditions=3 source_seconds=6 deadline=10m54s`.
2. **iPhone fullscreen + burned-in logo** (ADR 0005): CSS fullscreen container on iPhone,
   native fullscreen intercepted, parent helper `embed-sdk.js`; migration `00002` + `mediactl
   tenant set-watermark`; ffmpeg overlay. Tests: `TestBurnedInLogo` (red logo pixels at
   top-right and bottom-left), `TestPrepareLogo` (non-PNG, oversize, trailing junk stripped).
   On the stack (libx264): 50 % red logo over the cyan test pattern renders as (128,128,128) at
   the top-right of the 1080p rendition.

## Phase 5 — Delivery & player

### Plan
- nginx: `/hls/<token>/<expires>/<videoID>/<file>` served from disk via `alias`, `secure_link`
  with `md5("<expires>:<videoID>:<secret>")`; 403 for bad *and* expired links; file-name allow-list;
  playlists `max-age=10`, segments/init/poster `max-age=31536000, immutable`.
- `POST /v1/videos/{id}/playback-token` (viewer_id, ttl 60 s…`PLAYBACK_TOKEN_MAX_TTL`), returns
  embed/HLS/poster URLs with the same expiry.
- `/embed/{id}?token=<embed token>`: HTML template, no inline script, CSP `frame-ancestors` from
  tenant domains (`'none'` when empty or on error pages), `Referrer-Policy: no-referrer`.
- Player: hls.js (or native HLS), watermark with viewer ID moving every 6–12 s, re-attached if
  removed; fullscreen on the wrapper so the watermark stays visible.

### Done when
- Expired or modified token → 403; embed doesn't open on a non-allowed site; works in phone and
  desktop browsers.

### Evidence so far
```
POST /v1/videos/efdfb7b5-…/playback-token {"viewer_id":"student-42","ttl_seconds":600} -> 201
valid master.m3u8         200 application/vnd.apple.mpegurl  Cache-Control: private, max-age=10
720p/index.m3u8 (relative) 200 application/vnd.apple.mpegurl
720p/init.mp4, seg_00000.m4s 200 video/mp4 / video/iso.segment  max-age=31536000, immutable
poster.jpg                200 image/jpeg
tampered token            403
tampered expiry           403
token reused for other video 403
correctly signed but expired (signed independently in Python) 403
independently signed, valid  200   (proves Go and nginx compute the same token)
../ traversal to uploads/ (raw and %2e%2e) 404 ; unknown file name 404
```
- `TestPlaybackTokenAndEmbed`: 401/404/409/400 cases for the token endpoint; embed with
  tampered / expired / other-video / upload-kind / missing token → 403 and `frame-ancestors 'none'`;
  valid → 200 with `frame-ancestors myrobo.uz`; deleted video → 404; template not served as asset.
- Browser e2e (`e2e/player_e2e.py` in `mcr.microsoft.com/playwright/python:v1.65.2-noble` +
  Google Chrome; service exposed as `https://media.test`, parent pages on `https://myrobo.uz`
  (allowed) and `https://evil.example` (not allowed)), 60 s 1080p video, final run:
```
desktop-chrome          ok  t=2.0 hls.js levels=[360,720,1080] wm moved  evil blocked  fs=native
desktop-firefox         ok  t=2.0 hls.js levels=[360,720,1080] wm moved  evil blocked  fs=native
desktop-webkit          ok  t=2.3 hls.js levels=[360,720,1080] wm moved  evil blocked  fs=native
mobile-chrome-pixel7    ok  t=2.5 hls.js levels=[360,720,1080] wm moved  evil blocked  fs=native
mobile-safari-iphone15  ok  t=2.2 hls.js levels=[360,720,1080] wm moved  evil blocked
                        fs=pseudo: iframe fills viewport, playing in fullscreen, watermark
                        visible, <video> not natively fullscreen, restored on exit
```
  The first attempt of this session ran on a 6 s clip; the iPhone fullscreen screenshot was black
  because the clip had ended — the test now asserts playback advances while in fullscreen.
  Screenshots were inspected (blocked frame on evil.example shows the browser's error page).

Phase 5 criteria: expired/modified token → 403 ✔; embed blocked on non-allowed site ✔ (5
browsers); plays on phone and desktop browsers ✔ (emulated; physical devices under Needs Jaloliddin).

---

## Phase 6 — Webhooks

### Plan
- `internal/webhook`: per-endpoint secret (`whsec_…`, shown once, stored AES-256-GCM encrypted
  with `WEBHOOK_ENCRYPTION_KEY`), `Publisher` implementing `video.Events` (delivery rows + River
  jobs in the same transaction as the state change), `Sender` River worker.
- Signature: `X-Signature: sha256=<hex HMAC-SHA256(secret, "<X-Webhook-Timestamp>.<body>")>`,
  plus `X-Webhook-ID` (event id, for dedupe), `X-Webhook-Event`, `X-Webhook-Delivery`.
- Retries: exponential `WEBHOOK_RETRY_BASE`×2^(n-1) ±20 % jitter, capped at 6 h,
  `WEBHOOK_MAX_ATTEMPTS` (15 ≈ 2 days); every attempt recorded on `webhook_deliveries`.
- SSRF protection: https only, no redirects, no proxies, dialer refuses private/loopback/
  link-local/CGNAT/multicast addresses (unless `WEBHOOK_ALLOW_PRIVATE=true`, dev only).
- API: `POST/GET /v1/webhooks`, `DELETE /v1/webhooks/{id}`, `GET /v1/webhooks/{id}/deliveries`,
  `POST /v1/webhooks/{id}/test`. Events: `video.ready`, `video.partial_ready`, `video.failed`,
  `video.deleted` (+ `webhook.test`).
- `docs/webhooks.md` with verification snippets (Go, Python, Node, PHP);
  `examples/webhook-receiver` (Go) used for the end-to-end check.

### Done when
- A test receiver verifies the signature; if it is down, the message still arrives later.

### Evidence
Tests (`make DOCKER=podman test-integration` all ok, `make lint` 0 issues):
- `TestSignVerify`, `TestBackoff` (30 s → 6 h cap, 15 attempts ≈ 1–2 days), `TestValidateURL`
  (http, RFC1918, 169.254.169.254, ::1, localhost, credentials rejected), `TestPublicAddr`,
  `TestClientBlocksPrivateAddresses` (dial to 127.0.0.1 refused, redirects not followed),
  `TestSealer` (wrong tenant AAD / tampered / other key fail).
- `TestDeliveryWhenReceiverComesBackLater` (River + Postgres): receiver port closed → 2 failed
  attempts ("connection refused", status pending) → receiver started on the same port →
  delivered at attempt 3, signature verified by a receiver using `webhook.Verify`; other tenant
  and unsubscribed endpoints received nothing.
- `TestWebhookEndpoints`: validation errors, secret shown once and stored encrypted, list hides
  secret, cross-tenant 404, test event → delivery + job, unsubscribed event not delivered.

Compose stack (`WEBHOOK_RETRY_BASE=10s`), example receiver `examples/webhook-receiver` run as a
container on the compose network:
```
11:40:05 endpoint registered (http://webhook-receiver:9999/hook), receiver NOT running; video uploaded
11:40:22 video.ready         pending attempts=2  "lookup webhook-receiver … no such host"
         video.partial_ready pending attempts=2  (same)
11:40:22 receiver container started
11:40:38 receiver: VERIFIED event="video.ready" …
11:40:40 receiver: VERIFIED event="video.partial_ready" …
deliveries: both succeeded, attempts=3, last_status_code=204
```
Python verification snippet from `docs/webhooks.md` verified a Go-signed payload (UTF-8 body)
→ True; tampered body / wrong key → False. Node/PHP snippets are not executed here (no runtimes).
Design: ADR 0007.

---

## Phase 7 — MyRobo integration (client-side examples only)

Scope rule: nothing outside `examples/myrobo/` is MyRobo-specific; no other repository touched.

### Plan
- `examples/myrobo/README.md`: integration guide (operator setup, teacher upload, webhook,
  student playback, migration, security rules for the LMS side).
- `media_client.py`: stdlib-only Python client (create/get/delete video, resumable tus upload with
  persisted state, playback token, webhook registration, signature verification).
- `webhook_handler.py`: WSGI receiver that verifies signatures, dedupes events and opens lessons
  (demo SQLite store).
- `teacher_upload.html`: browser upload with tus-js-client 4.3.1 (SRI-pinned) using the
  per-video upload token issued by the LMS backend.
- `student_lesson.html`: embed snippet + `embed-sdk.js`.
- `migrate_existing.py`: idempotent, resumable migration of existing lesson videos from a CSV.
- Demo run of one course end to end against the compose stack.

### Done when
- At least one course works fully on the new service. (Real MyRobo course needs MyRobo-side
  work → "Needs Jaloliddin"; here: a demo course driven by the example code.)

### Evidence (demo course "robo-101" on the compose stack, driven only by examples/myrobo code)
```
# LMS backend registers its webhook (media_client.create_webhook) ->
#   endpoint 28e96be8-…, events [deleted, failed, partial_ready, ready]
# webhook_handler.py runs as container "lms-webhook" (python:3.13-alpine) on the compose network

$ migrate_existing.py --csv lessons.csv --stop-after-bytes 16777216     # 3 lessons, simulated crash
state: 101 done, 102 done, 103 offset=16777216 (of 30065176)
$ migrate_existing.py --csv lessons.csv                                   # resume
[skip] 101, [skip] 102, lesson 103: 25165824/… -> 30065176/30065176, [ok] lesson 103
$ migrate_existing.py --csv lessons.csv                                   # idempotent
[skip] 101 / 102 / 103 ; mapping.csv written

# events reached the handler BEFORE the mapping was imported; lessons still opened
lesson_availability: 101 ready 1 | 102 ready 1 | 103 ready 1

# students: player_e2e.py per lesson video, 5 browsers each (allowed origin plays, watermark
# moves, evil.example blocked, iPhone pseudo-fullscreen keeps watermark):
lesson 101: chrome ok, firefox ok, webkit ok, pixel7 ok, iphone15 ok
lesson 102 (rotated phone video, 720x1280): all 5 ok
lesson 103 (60 s 1080p, levels 360/720/1080): all 5 ok

# teacher upload: teacher_upload.html + tus-js-client 4.3.1 (SRI) with upload token, cross-origin
teacher_upload_e2e.py: desktop-chrome ok ("Yuklandi…"), mobile-safari-iphone15 ok
lesson 104 linked to the Chrome-uploaded video -> webhook -> 104 ready 1
playback URLs issued for student-7 / student-8
```
- `examples/myrobo/test_examples.py` (6 unit tests: bad/stale signature, dedupe, out-of-order,
  event-before-link, failed) — `python3 -m unittest test_examples` OK.
- Harness notes: CSV mapping uses `\r\n` (strip it in shell loops); Playwright WebKit drops binary
  bodies of *intercepted* requests, so the WebKit upload runs without the proxy (page on
  http://myrobo.uz uploading directly, cross-origin) — not a product issue. Proxied tests rewrite
  tus `Location` because the dev service's `PUBLIC_BASE_URL` is localhost.

---

## Phase 8 — Observability & pilot metrics

### Plan
- Worker metrics (`internal/metrics`): transcode job/rendition durations and outcomes, webhook
  attempt outcomes; DB collector for queue depth (`river_job` by queue/state), videos by status
  and storage bytes (source vs HLS) + total ready video seconds (cost per video hour).
- QoE: player sends `navigator.sendBeacon` deltas every 30 s and on page hide to
  `POST /v1/qoe` (auth: embed token, accepted up to 1 h after expiry; values clamped; 4 KiB
  body cap). Metrics: startup time histogram, watch/rebuffer seconds, rebuffer events, errors by
  type, bytes downloaded, sessions — labelled by tenant and device class (bounded cardinality).
- nginx JSON access logs (HLS bytes per request) → Loki via Grafana Alloy; all service logs too.
- `deploy/observability/`: Prometheus (scrape + alert rules), Alertmanager, Loki, Alloy, Grafana
  with provisioned datasources + dashboard JSON; compose overlay `docker-compose.observability.yml`.
- Alerts: target down, 5xx ratio, transcode failure ratio, transcode backlog, webhook failures,
  rebuffering ratio > 1 %, startup p95 > 2 s (pilot criteria).
- `docs/cost.md`: disk and traffic per hour of video, measured.

### Done when
- The dashboard shows all pilot metrics in real time.

### Evidence
- Tests: `TestRecordBeacon` (clamping, NaN/Inf, unknown error types), `TestDeviceClassAndHeight`,
  `TestQoEBeacons` (valid 204, 30-min-expired token within grace 204, 2 h expired 401, upload-kind
  token 401, bad JSON 400, 5000 B body 413, values visible on /metrics). Full suite + lint green.
- `make DOCKER=podman obs-up`: Prometheus targets api, worker, loki, alertmanager, prometheus —
  all `up`; 10 alert rules loaded.
- Traffic generated: uploads (incl. a corrupt one), transcodes, 5-browser playback (beacons).
- `deploy/observability/check_dashboard.py` (runs every panel's query through Grafana's API,
  last 60 min): **all 27 data panels return data** — pilot criteria (failure rate, avg startup,
  rebuffering ratio, fatal errors, concurrent viewers, firing alerts), playback quality,
  processing (rendition times, outcomes, queue length, videos by status, webhooks, uploads),
  service health, cost (disk per video hour HLS/source, traffic per watched hour, total, nginx
  HLS bytes and statuses from Loki) and the Loki logs panel.
- Grafana screenshot inspected (Chrome): values update with the 30 s refresh.
- Alerting end to end: Alertmanager `/api/v2/alerts` shows `WebhookDeliveriesFailing` active —
  correct, the test receivers from Phase 6/7 were removed and their deliveries keep failing.
- Measured cost (docs/cost.md): HLS 0.41 / 1.29 / 2.18 GB per video hour for 360p/720p/1080p
  (3.88 GB total for a 1080p source).
- QoE sanity: two artifacts found and handled — (1) stalls in background tabs were counted as
  rebuffering → now excluded while `document.hidden`; (2) a non-fatal `fragLoadTimeOut` in every
  proxied e2e session is caused by Playwright's request proxy: playing the embed page directly
  (no proxy) in Chrome and Firefox gave 0 errors, 0 rebuffering, startup ≈ 100 ms.
- e2e flakiness: one all-browsers-in-one-process run hung (cause not identified); `make e2e` now
  runs one container per browser with `--timeout`, which passed every time since.

---

## Phase 9 — Hardening

### Plan
1. **Rate limiting** (in-process token buckets, 429 + `Retry-After`): per API key for `/v1/*`,
   separate bucket for `playback-token`, per client IP for public endpoints (embed, QoE,
   upload-token uploads) and for failed authentication; nginx `limit_req` as an outer layer.
2. **Secrets from files** (`*_FILE` env vars) so Swarm secrets can be used.
3. **Security scan**: `govulncheck`, Trivy on the api/worker images; fix criticals.
4. **Swarm `deploy/stack.yml`** with resource limits, secrets, placement for the shared media disk.
5. **Backups**: Postgres `pg_dump` every 6 h with retention; media via restic (encrypted,
   deduplicated). **Restore drill** into a separate, fresh stack and verify playback.
6. **Load test** (k6): many concurrent viewers through nginx + several parallel uploads.

### Done when
- Restore from backup works; load test errors stay under the threshold; no critical vulnerabilities.

### Evidence
Rate limiting / secrets (tests green, lint 0 issues):
- `TestLimiter` (burst, refill, independence, sweep), `TestLimitByIPMiddleware` (429 +
  `Retry-After`), `TestRateLimits` (60 rapid calls with one key → 40+ OK then 429; 12 bad keys from
  one IP → 429 before credential checks), `TestSecretFiles` (`*_FILE`, both-set error, missing file).

Security scan:
```
govulncheck ./...                                   -> No vulnerabilities found.
trivy (HIGH,CRITICAL) media-service-api:dev         -> alpine 0, api 0, mediactl 0
trivy (HIGH,CRITICAL) media-service-worker:dev      -> alpine 0, worker 0, mediactl 0
upstream postgres:18-alpine                          -> CRITICAL CVE-2025-68121 (gosu's Go stdlib) + 7 HIGH libxml2
  -> deploy/postgres (gosu removed, su-exec, libxml2 upgraded) -> 0 HIGH/CRITICAL
upstream nginx:1.30.8-alpine                          -> 6 HIGH libxml2 -> deploy/nginx (upgraded) -> 0
```
Swarm: `deploy/stack.yml` passes `docker compose config` (only "Swarm-only field" warnings).

Backup + restore drill (separate fresh stack `media-restore`, own empty volumes, port 8100):
```
pg-backup (ONCE=1)   -> media-20261130T125625Z.dump (archive verified, sha256)
media-backup (ONCE=1)-> restic snapshot e8f65704 (2.33 GiB), restic check: no errors found
restore-pg.sh        -> checksum OK; "26 videos, 43 renditions"
restore-media.sh     -> Restored 410/409 files/dirs (2.331 GiB) in 0:01; 344 files
                        (= 369 source files − 25 excluded tusd .info files)
sha256 over all videos/ + tenants/ files: source 97d5561c… == restored 97d5561c…
DB row counts (tenants, api_keys, videos, renditions, webhook_endpoints, deliveries): identical
restored stack: same API key lists 25 live videos; playback URL master 200, segment 200;
make e2e on :8100 -> desktop-chrome ok, mobile-safari-iphone15 ok
```
Issues found and fixed during the drill: concurrent `restic init` from two runs corrupted a new
repo (drill artefact; scripts now trap SIGTERM, one backup service only); restores from a
read-only repo hung waiting for a lock → `restic --no-lock restore`.

Load test (`make loadtest`, k6 1.8.3, 200 concurrent viewers in real time on the 720p
rendition + 4 parallel uploaders, 3 min):
```
http_req_failed: 0.00% (0 of 12119)   checks: 100% (11520/11520)
segment_ttfb p95 1.33 ms   segment_download p95 3.02 ms   data received 13 GB (63 MB/s)
segments served 8844, uploads 60 (all 60 transcoded to ready; avg upload->ready 65 s with
1 transcode worker), playback tokens/embed/QoE all 2xx, 429s during the test: 0
```
(Local single host — numbers show correctness under concurrency, not production capacity; rerun
on the real ARM64 nodes.)

Phase 9 criteria: restore from backup works ✔; load test errors under threshold (0 % < 1 %) ✔;
no critical vulnerabilities ✔ (and no HIGH).

---

# Final summary

## What was built
A self-hosted video service in Go (module `media-service`, branch `feat/roadmap`, 27 commits incl. the initial one on `main`):

- **API** (`cmd/api`, chi): tenants' API keys (hashed, constant-time), `POST/GET/DELETE
  /v1/videos`, resumable uploads with tusd v2 as a library (per-video upload tokens for browsers,
  size/quota limits), playback tokens, embed page, webhooks CRUD + delivery history, QoE beacons,
  `/healthz` `/readyz` `/metrics`, rate limiting, request IDs, JSON logs.
- **Worker** (`cmd/worker`, River on Postgres): ffprobe validation with protocol/demuxer
  whitelists, H.264/AAC HLS fMP4 4 s ladder 360/720/1080 by short side (rotation aware, no
  upscale), fast publish (360p first), poster, optional burned-in tenant logo, duration-based
  deadlines, per-video advisory lock, crash rescue, purge/maintenance jobs, signed webhook sender
  with exponential backoff and SSRF guard.
- **Delivery**: nginx serves HLS from disk with `secure_link` (token in the path), strict file
  allow-list, cache headers; embed player (hls.js 1.7.4 / native HLS) with moving viewer
  watermark, iPhone-safe CSS fullscreen, CSP `frame-ancestors` per tenant.
- **Operations**: `mediactl` (migrations, tenants, API keys, watermark logo, uploads), Prometheus
  metrics + alert rules, Loki/Alloy logs, Grafana pilot dashboard, backups (pg_dump + restic) with
  a tested restore, Swarm stack, multi-arch CI with Trivy.
- **MyRobo**: reference integration in `examples/myrobo/` (client, webhook handler, teacher
  upload page, student embed, migration script) — verified with a demo course.
- Docs: ADRs 0001–0009, `docs/webhooks.md`, `docs/cost.md`, `docs/deploy.md`,
  `deploy/backup/README.md`.

## How to run it
See `README.md`. Locally: `make up` (or `make DOCKER=podman up`), `make obs-up` for
monitoring, `make test-integration`, `make lint`, `make e2e`, `make loadtest`, `make security`.
Production: `docs/deploy.md`.

## Still under "Needs Jaloliddin"
See the list at the top: module path / GitHub + CI run, physical iPhone check, tenant logo,
everything on the MyRobo side (stack, domain, keys, migration CSV, first real course), alert
channel, Grafana access, a real Swarm deployment (registry, domain/TLS, secrets, node labels),
off-host backup target.

## Known limitations
- **Storage is local disk**: api, worker and nginx must run on the node that holds `/srv/media`;
  horizontal scaling needs the planned SeaweedFS/S3 backend.
- **Not tested on real infrastructure**: no Swarm cluster, no arm64 image build (no QEMU here; CI
  builds them), CI never ran on GitHub, load test on a single local host.
- **Browsers**: tested with Playwright (Chrome, Firefox, WebKit, Pixel 7 and iPhone 15 emulation),
  not physical devices; iOS native fullscreen interception needs a real iPhone.
- **Watermark** is a deterrent (client-side overlay) plus an optional static burned-in logo — not
  DRM and not per-viewer forensic watermarking.
- **Rate limits are per API replica** (in memory).
- **Backups**: 6 h RPO for metadata (no WAL archiving); restore drill used a local repository.
- **Source uploads are kept** after successful transcoding (re-encode possible) and count toward the
  tenant quota; HLS output does not count toward the quota.
- **Webhooks**: at-least-once and unordered; no manual replay endpoint for `failed` deliveries yet.
- **Dev on rootless podman**: after an api container restart nginx may answer 502/504 for up to
  ~10 s (DNS re-resolve); containers can't reach host processes (webhook receivers in containers).
- The e2e harness has two known artefacts (Playwright proxy causes a non-fatal `fragLoadTimeOut`;
  WebKit drops intercepted upload bodies) — handled in the tests, not product issues.

---

## Phase 10 — Admin dashboard (internal)

### Plan
- Package `internal/admin` (handlers, sessions, CSRF, auth, i18n) + `web/admin` (templates, CSS,
  JS, vendored htmx 2 and tus-js-client, embedded with `go:embed`), mounted by `cmd/api` at `/admin`.
- Migration: `admins`, `admin_sessions`, `admin_audit_log` (+ `videos` retry support).
- Auth: argon2id (`golang.org/x/crypto/argon2` — the only new dependency, required by the
  argon2id rule), TOTP (RFC 6238, stdlib), sessions in Postgres (token hash only), cookie
  `__Host-ms_admin` HttpOnly/Secure/SameSite=Strict, idle 30 min / absolute 12 h, CSRF token per
  session (form field or `X-CSRF-Token` header) + same-origin check, login rate limit per IP
  and account lockout, audit log of every admin action, strict CSP (no inline script/style,
  htmx eval and inline indicator styles disabled).
- Pages: overview, tenants (+domains, quotas, burn-in logo), API keys, videos (filters, search,
  detail with renditions/ffprobe/job attempts/player preview/retry/delete), upload (drag-and-drop
  tus with resume), webhooks (endpoints, deliveries, resend), audit log, account (2FA, password).
- `mediactl admin create|list|unlock|reset-2fa`.
- Tests: unit (argon2, TOTP vectors, i18n completeness), integration (login, lockout, rate limit,
  2FA incl. replay, CSRF on every POST route, idle/absolute expiry, logout, authorization on
  every route via router walk, audit), Playwright e2e (login+2FA, upload, video detail) one
  browser at a time; screenshots of every page into `docs/admin-screenshots/`.

### Done when
- Every page works end to end against the dev stack, all security tests pass, screenshots of each
  page are in `docs/admin-screenshots/`.

### Evidence
Tests (`make DOCKER=podman test-integration`: all 12 packages ok; `make lint` 0 issues;
`govulncheck` none; Trivy HIGH/CRITICAL 0 for api/nginx images after the change):
- `TestPasswordHashing` (argon2id PHC, wrong/malformed/oversized-params hashes, policy),
  `TestTOTP` (RFC 6238 vectors, ±1 step, too old, provisioning URI), `TestI18nComplete` (uz/en
  parity, every template key exists), `TestTemplatesParse`, `TestSafeNext` (open-redirect cases).
- `TestLoginLogoutAndHeaders`: anonymous → login redirect; strict CSP (no `unsafe-*`), `DENY`
  framing, no inline script/handlers/style attributes; login without CSRF 403; wrong password and
  unknown account both 401; cookie `__Host-ms_admin` HttpOnly+Secure+SameSite=Strict+Path=/; raw
  token not in DB; logout invalidates a replayed cookie; audit with IP.
- `TestLockout` (5 failures from 5 IPs → locked; correct password refused with the same message;
  `account.locked` audited; unlocked after the duration), `TestLoginRateLimitPerIP` (10 then 429 +
  Retry-After, other IP unaffected).
- `TestTwoFactor`: enrolment (wrong code refused, secret sealed), password-only session can't reach
  pages and sees no navigation, wrong code 401, correct code → full session, **replayed code
  rejected** (`login.totp_replay`), pending session expires after 5 min, disabling needs password+code.
- `TestRequire2FAConfig`, `TestSessionExpiry` (idle 30 min → `session_expired`, row deleted;
  absolute lifetime enforced despite activity).
- `TestAuthorizationOnEveryRoute`: router walk, **54 (route, identity) pairs** — anonymous and
  MFA-pending get login redirect (GET) or 403 (POST) on every non-public route.
- `TestCSRFOnEveryStateChangingRoute`: every POST route × {no token, wrong token, right token with
  `Sec-Fetch-Site: cross-site`, right token with foreign `Origin`} → 403; header token accepted.
- `TestPagesEndToEnd`: tenant create/update/invalid domain/logo set+preview+clear, API key shown
  once and authenticates, revoke disables it, video filters + htmx partial, failed video retried
  to `uploaded`, htmx delete → `HX-Redirect`, upload token JSON, webhook resend (same event id, new
  delivery, job enqueued), every page 200, audit has all actions and filters, English UI.
- `TestRetryTranscode` (video service) and state-machine tables updated for `failed → uploaded`.

Dev stack, Playwright (`e2e/admin_e2e.py`, one browser per container run):
```
chrome (http, full run with screenshots)
  ok password login, 2FA enrolled, 2FA step shows no navigation, login with password + TOTP
  ok session cookie flags {httpOnly, secure, sameSite: Strict}
  ok every page (/admin/tenants, apikeys, videos, webhooks, audit, account), htmx filter, English UI
  ok upload interrupted after first chunk (progress before drop = 39 %)
  ok upload resumed after page reload: status "Davom ettirilmoqda…", same video id, completed
  ok video detail: ready, 2 renditions, job attempts, ffprobe metadata
  ok player preview plays (t=1.7 s) with watermark admin:ops@media.local
  ok mobile 390 px: overview, videos, video detail — no horizontal page scroll
  ok no console errors (after adding an inline favicon; the deliberate aborted chunks excluded)
webkit, firefox, chrome over https://localhost:8443 (make dev-tls): login + TOTP, cookie flags,
  video detail, player — all ok, no console errors
```
Screenshots: `docs/admin-screenshots/` — 01 login, 02 2FA step, 03 overview, 04 tenants,
05 tenant, 06 API keys, 07 videos (+07b English), 08 upload done, 09 upload interrupted,
10 webhooks, 11 webhook deliveries, 12 audit, 13 account, 14 video detail, 15–17 mobile.

Issues found and fixed while doing this:
- MFA-pending pages showed the navigation and a Logout button (found by the e2e) → only fully
  authenticated sessions see navigation/account data (test added).
- Mobile tables squeezed long failure reasons into a 10 000 px page → tables scroll inside cards,
  reasons clamped to 3 lines.
- `.dockerignore` didn't exclude `deploy/backups` → 2.7 GB build context containing backup data;
  now excluded (build context 429 kB).
- WebKit rejects `Secure`/`__Host-` cookies on `http://localhost` (correct browser behaviour) →
  optional dev HTTPS listener: nginx locations moved to `media-locations.inc`, `deploy/compose.tls.yml`,
  `make dev-tls` (self-signed cert); production already requires HTTPS.

Phase 10 criteria: every page works end to end against the dev stack ✔; all security tests pass ✔;
screenshots of each page in `docs/admin-screenshots/` ✔. Design: ADR 0010.

---

## Single-command local stack (root docker-compose.yml)

### Plan
- One `docker-compose.yml` at the root replacing `deploy/docker-compose.yml`,
  `deploy/docker-compose.observability.yml`, `deploy/compose.podman*.yml`, `deploy/compose.tls.yml`.
- Profiles: core (default: postgres, migrate, prepare, api + /admin, worker, nginx, init),
  `monitoring` (prometheus, alertmanager, loki, alloy, grafana), `backup` (pg-backup,
  media-backup), `full`. Healthchecks on every long-running service, `depends_on` with
  `service_healthy` / `service_completed_successfully`, named volumes, worker CPU/memory limits,
  restart policies; only multi-arch base images.
- One-shots: `prepare` (media volume owner + self-signed dev TLS cert via `mediactl dev-cert`),
  `migrate`, `init` (`mediactl demo-init`: admin from env, Demo tenant, API key kept in a volume,
  `testdata/sample_1080p.mp4` uploaded through the public API, prints URLs; idempotent).
- `.env.example` + `make init-env` (random secrets, podman detection); Makefile `up`, `up-full`,
  `down`, `logs`, `ps`, `demo`, `reset` (confirmation).

### Done when
- Clean machine: `make init-env && make up-full` → everything healthy, no manual steps; demo video
  plays via the printed embed URL; admin login works; Grafana shows live data; `make down &&
  make up-full` keeps all data.

### Evidence
Clean-room test: fresh `git clone` into a scratch directory, `make init-env`, project name set to
`mediaclean` in the generated `.env` (only so its volumes can't collide with the existing dev
volumes on this machine — on a clean machine the default works), podman 6.2 rootless.
```
make init-env                    -> "created .env for podman", mode 0600, OOM_SCORE_ADJ=500, podman socket
podman compose --profile full build --no-cache   -> all images built from scratch in 1m50s
mediaclean volumes before: 0
make up-full (empty volumes)     -> exit 0 in 67 s
  postgres, api, worker, nginx, prometheus, alertmanager, loki, alloy, grafana, pg-backup,
  media-backup: Healthy; prepare, migrate, init: exited 0
  init: admin created, tenant "Demo" created, API key created, sample_1080p.mp4 uploaded and
  transcoded; printed admin URL, credentials source (.env), API key, embed + HLS URLs
printed embed URL in Chrome and Firefox -> plays (t=3.3 s / 3.0 s, levels 360/720/1080, watermark "demo-viewer")
admin login (e2e/admin_e2e.py with ADMIN_EMAIL/ADMIN_PASSWORD from .env):
  chrome http://localhost:8000: password login, 2FA enrolment, TOTP login, cookie flags, demo video
  detail (3 renditions, job, ffprobe), player preview — all ok
  webkit https://localhost:8443 (cert from the prepare service): same — all ok
Prometheus targets: api, worker, loki, alertmanager, prometheus — all up
Grafana (check_dashboard.py, every panel through Grafana's query API): 26/27 panels with data;
  the WARN/ERROR log panel is empty because nothing warned (Loki holds 378 api/worker lines)
make down        -> 0 containers, 9 volumes kept
make up-full     -> exit 0 in 58 s, all 11 long-running services healthy
  init: "admin exists (password unchanged)", "tenant exists", "API key reused", "demo video exists"
  before/after: videos=1 (same id), admins=1 (2FA still on), tenants=1, keys=1, media files=16,
  Prometheus samples 31 -> 35 (history kept), Grafana login with same password 200;
  backups continued (pg dumps 1 -> 2, restic snapshots 1 -> 2)
make demo        -> fresh URLs, still 1 video / 1 tenant / 1 key / 1 admin; plays again
plain `podman compose up -d` -> exit 0, init re-ran idempotently
echo no | make reset -> "aborted, nothing deleted", 9 volumes still present
```
Then the scratch project was removed (`down -v`) and this repo's own dev environment moved to the
root compose with the old secrets carried over from `deploy/.env`: `make up-full` exit 0 in 51 s,
existing data intact (90 live videos), plus the new demo tenant/video.

Issues found and fixed on the way:
- `compose up --wait` reports a one-shot that exits (even with 0) as a failure unless another
  service depends on it → `make up*` waits for all services except `init`, then runs `init` to
  completion and checks its exit status.
- Healthchecks: Loki's image has no shell/HTTP client → thin image adding static busybox; Alloy has
  bash → `/dev/tcp` check; backup loops now touch a heartbeat file and return failures explicitly
  (`set -e` does not apply inside a function used as an `if` condition).
- `.dockerignore` now also excludes `.env` (the build context is the repo root).
- An idle system showed "No data" in several panels → queue gauges always report known queues (0),
  rebuffering / player-error panels fall back to 0.
- Docker CE appeared mid-session without access for this user → `make` uses docker only if its
  daemon answers, otherwise podman (see Needs Jaloliddin #11).

---

## Phase 12 — Admin v2: modern UI, multi-user roles, folder upload

### Plan
**Part 1 — design (gate).** New layout template with a left sidebar (3D icons + labels,
collapsible on desktop, off-canvas drawer with a hamburger on mobile), design tokens (colors,
radius, spacing, shadows) in CSS variables, light/dark themes with a toggle stored per user
(`admins.theme`, migration) and rendered server-side (`<html data-theme>`), transitions disabled
under `prefers-reduced-motion`. Icons: Microsoft Fluent Emoji **3D** (MIT) — only the used ones,
downloaded from the official repository, converted to WebP 48/96 px (`srcset`), licence vendored
and credited; Lucide (ISC) line icons for small buttons as an inline SVG sprite (no external
requests, CSP-safe). Strict CSP unchanged (no inline script/style), uz/en, `aria-label` on
icon-only buttons, visible focus rings, explicit width/height on images, `loading="lazy"` below
the fold. Only Overview, Videos and Upload use the new layout until approved; screenshots
(desktop + mobile, light + dark) → `docs/admin-screenshots/v2-preview/`, then **stop**.

**Part 2 — roles** (after approval): `admins` → users with `role` (`platform_admin`,
`tenant_admin`, `tenant_editor`, `tenant_viewer`) and `tenant_id`; permission table + middleware;
every query scoped by the session's tenant; invites (48 h, single use, sets password + forces 2FA);
last-admin protections; audit with tenant; matrix/IDOR/invite tests.

**Part 3 — folder upload** (after approval): `folders` table (per tenant, nested), folder UI,
directory picker + drag-and-drop of folders, upload queue (3 parallel tus, pause/resume/retry,
reload-safe), duplicate handling, role checks; Playwright in Chrome/Firefox/WebKit.

### Done when
- See docs/ROADMAP.md, 12-bosqich.

### Evidence — Part 1 design preview (2026-12-01)
- Code: `internal/admin/ui.go` (nav items, `i3d`/`i3dl`/`icon` helpers that only render vendored
  icons, theme handler), `web/admin/templates/layout2.html` + `sprite.html`, `static/admin2.css`,
  `static/admin.js` (drawer, collapse, theme), migration `00005_admin_theme.sql`,
  `web/admin/vendor_icons.py` (reproducible vendoring: 18 Fluent Emoji 3D icons × 48/96 px WebP,
  148 KB total; 24 Lucide 1.84.0 symbols). README "Third-party assets" credits both.
- Only `overview`, `videos`, `upload` use the new layout (`v2Pages` in `i18n.go`); every other page
  still renders the Phase 10 layout until the design is approved.
- Security: CSP header unchanged (no inline script/style; the sprite is inline SVG markup, the
  theme is a `data-theme` attribute). `POST /admin/account/theme` sits behind `requireAdmin` +
  `checkCSRF`, takes the user ID from the session only, accepts only `system|light|dark`; it is
  covered automatically by `TestAuthorizationOnEveryRoute` and `TestCSRFOnEveryStateChangingRoute`.
- `make test-integration` (real Postgres): all packages ok, incl. new `TestThemeAndSidebar`,
  `TestIconHelpers`, `TestTemplateIconsVendored`. `make lint`: clean.
- Browser run `e2e/admin_v2_shots.py` (Chrome in `localhost/media-e2e`, desktop 1440×900 and
  mobile 390×844 @2x): **78/78 checks ok** — theme toggle returns 204 and survives a reload
  (stored per user, mobile context sees the same theme), collapsed sidebar remembered, drawer opens
  and closes with Escape, no horizontal scroll, every image loads and has width/height, every
  button/link has an accessible name, text tokens ≥ 4.5:1 contrast on all surfaces in both
  themes, no console errors (no CSP violations).
- Screenshots (`docs/admin-screenshots/v2-preview/`): `{desktop,mobile}-{light,dark}-{overview,videos,upload}.png`,
  `mobile-{light,dark}-drawer.png`, `desktop-dark-overview-collapsed.png`,
  `desktop-dark-videos-empty.png`, `desktop-dark-overview-en.png`.
- Seed data for the screenshots was uploaded through the admin UI into the running dev stack:
  tenant "Akademiya" and six videos (one is `testdata/corrupt.mp4`, so a failure shows).
- Also fixed: `make up` & co. start the rootless podman API socket (`make engine`), which is not
  running after a reboot.
- Review round 1 (Jaloliddin, 2026-12-01): primary changed to blue → violet (`#2563eb` /
  `#7c3aed`; dark theme `#82a8ff`), sidebar 3D icons reduced to 24 px, dark theme moved from
  near-black to soft dark gray (`--bg #1c1f26`, `--surface #252a33`). The active language pill now
  uses the fixed button gradient (white text on the light dark-theme primary was weak). Screenshots
  regenerated; browser run 78/78 ok again (incl. ≥ 4.5:1 contrast). Waiting for approval again.
- Review round 2 (Jaloliddin, 2026-12-01): "palette not liked; sharper; all pages".
  - **Palettes** as token sets on `[data-palette]` (`static/admin.css`): A clean neutral (white /
    slate, indigo `#4f46e5`, no gradients), B modern blue (white, navy sidebar `#0b1f44`, blue
    `#0a64e0`, gradient only on the primary button), C dark-first premium (dark sidebar in both
    themes, emerald `#047857` / `#34d399`). Sidebar colours are separate tokens. The previous palette
    stays the default as a placeholder.
  - **`/admin/_design`** (dev only): the same live Overview numbers and first five videos in each
    palette × light/dark, side by side; buttons apply a palette to the whole panel (HttpOnly
    SameSite=Strict cookie, CSRF-protected POST). Registered only with `ADMIN_DESIGN_PREVIEW=true`
    (default false; compose passes the .env value, `.env.example` keeps it false, the Swarm stack
    does not set it); otherwise 404 and the cookie is ignored. Roles do not exist yet — every
    admin is platform-level today; **Part 2 must put this route in the permission table as
    `platform_admin` only** (or drop it once a palette is chosen).
  - **Sharper**: body text near-black (`#0b1220`) / near-white (`#f3f5f8`); muted text darkened;
    cards with 1px borders and no shadow (shadow only on the drawer/skip link); no gradients on
    backgrounds/cards (only the tenant-logo transparency checkerboard, which is functional); system
    font stack, weights 400/600, antialiased smoothing; 4/8 px spacing tokens; table line height
    18 px; one 36 px control height; no backdrop blur.
  - **3D icons**: `srcset="…-48.webp 48w, …-96.webp 96w" sizes="<px>px"` + width/height; the helper
    refuses sizes above 48 px (biggest source is 96 px → no upscaling on 2x screens); no
    filters/transforms on icons. Checked in the browser by comparing the drawn size × DPR with the
    pixel size of the file actually chosen.
  - **All pages** on the new layout (login, 2FA step, error, overview, videos, video detail,
    upload, tenants, tenant, API keys, webhooks, webhook detail, audit, account, design); the
    Phase 10 `layout.html`/`admin.css` were replaced. Tables become cards on mobile.
  - Evidence: `make test-integration` all 12 packages ok (new `TestDesignPreview`), `make lint` 0
    issues. `e2e/admin_v2_shots.py`: **409/409 checks ok** — 15 pages × desktop/mobile ×
    light/dark plus the 6 comparison panels and 3 palettes × light/dark on Overview/Videos: no
    horizontal scroll, images load and are sized, 3D icons never upscaled and unfiltered, controls
    labelled, theme per user, drawer, collapsed sidebar, no console/CSP errors; contrast of 27
    token pairs per page/panel (text, muted, accent, status colours on every surface; sidebar text;
    button text) ≥ 4.5:1 everywhere — lowest 4.58 (`--ok` on palette C light background).
    `--warn` (light) was darkened to `#8f5500` after it measured exactly 4.5.
  - Screenshots: `{desktop,mobile}-{light,dark}-<page>.png` for every page above,
    `mobile-*-drawer`, `desktop-dark-overview-collapsed`, `desktop-dark-videos-empty`,
    `desktop-dark-overview-en`; `palettes/compare-{a,b,c}.png` (light + dark side by side, 1920 px),
    `palettes/compare-all(-mobile).png`, `palettes/{a,b,c}-{light,dark}-{overview,videos}.png`.
  - Dev data added for the screenshots: webhook endpoint `https://lms.example.invalid/hooks/media`
    on the Demo tenant (deliveries fail by design) and a throwaway admin `screens-2fa@media.local`
    with 2FA (to show the second sign-in step; password and TOTP secret only in the session
    scratchpad, not in the repo).
- **Approved** (Jaloliddin, 2026-12-01): palette B + overall design. B is now the only token set in
  `admin.css`; palettes A/C, `/admin/_design`, the palette cookie and `ADMIN_DESIGN_PREVIEW` are
  removed. The throwaway admin `screens-2fa@media.local` was deleted from the dev database (its
  12 sessions cascaded; audit rows keep the email) and its scratchpad password/TOTP files were
  deleted. The failing demo webhook (`https://lms.example.invalid/hooks/media`, Demo tenant) stays
  for now — **remove before the pilot** (listed under Needs Jaloliddin).

### Evidence — Part 2: users, roles, tenant isolation (2026-12-01)
- Migration `00006_users_roles.sql`: `admins.role/tenant_id/require_2fa/invited_by`, nullable
  `password_hash` (pending invite), DB CHECK platform_admin ⇔ no tenant; `admin_invites`
  (SHA-256 of token, expiry, used_at); `admin_audit_log.tenant_id`. Applied to the dev database:
  the existing `admin@media.local` became `platform_admin`.
- Code: `internal/admin/roles.go` (roles, permission table, scope, `require`), `users.go` (users,
  invites, last-admin guard), every handler/query in `pages.go` scoped by the session tenant
  (404 outside), routes grouped by permission in `server.go`, pages `users`, `user`, `invite`,
  role-aware menus/buttons. Design: ADR 0011.
- Tests (`internal/admin/roles_integration_test.go`, real Postgres), all passing:
  - `TestRoleMatrix`: every non-public admin route (36, read from the router; a route missing from the
    route→permission table fails; logout excluded as it ends the session) × platform_admin, tenant_admin, tenant_editor, tenant_viewer of
    tenant A and a tenant_admin of tenant B: allowed → access, missing permission → 403, tenant B
    admin on tenant A's objects → 404.
  - `TestIDORCrossTenant`: A's admin/editor/viewer on B's video, API key, webhook endpoint,
    delivery, user, tenant and on the platform admin (17 object routes, GET and POST): 404/403,
    and afterwards nothing of B changed; lists with `?tenant=B` or B's search terms show nothing
    of B; forged `tenant_id=B` on upload/API key/user creation lands in A; a tenant admin cannot
    create or promote to platform_admin.
  - `TestInvites`: no password field or hash on the users page; pending user cannot sign in;
    invite CSRF; weak password keeps the link valid; accept → signed in but only the account
    page until 2FA is enrolled; reuse rejected; expired after 48 h; disabled user's invite
    rejected; a new link revokes the old one; garbage tokens rejected; acceptance audited with
    tenant and IP; required 2FA cannot be disabled.
  - `TestLastAdminAndSelfProtection`: last active tenant_admin cannot be demoted/disabled (a
    pending admin does not count); no self role change/disable/2FA reset; **concurrent** mutual
    disabling of two tenant admins and of two platform admins leaves exactly one active.
  - `TestUserManagementAndAudit`: role change effective on the next request of the same session,
    disable ends sessions and blocks sign-in, enable, 2FA reset; audit rows carry tenant + IP; a
    platform admin's action on A's video is in A's log; A's audit page shows nothing of B;
    `access.denied` audited.
  - `TestNavigationFollowsRole`: menus show only usable entries (cosmetic).
- `make test-integration`: all packages ok. `make lint`: 0 issues.

### Evidence — Part 3: folders and folder upload (2026-12-01)
- Migration `00007_folders.sql` (folders, `videos.folder_id`, composite tenant foreign keys,
  case-insensitive unique names per parent). Code: `internal/admin/folders.go`, folder browsing in
  `pages.go`/`videos.html`, `folder_delete.html`, new `upload.html` + `upload.js` (queue),
  `video.Service.CreateIn` (folder + duplicate modes). Design: ADR 0011.
- Go tests (real Postgres): `TestFolders` (create/duplicate/invalid names, rename, move, cycles,
  20-level limit, idempotent folder paths, titles from file names, 409 / keep both "(2)", "(3)" /
  replace, folder view vs. flat search, confirm-before-delete, empty delete, audit, viewer
  read-only), `TestCreateInFolderAndDuplicates` (service; DB refuses another tenant's folder),
  `TestTitleFromFilename`, `TestCleanFolderName`; role matrix and IDOR extended to the 6 folder
  routes and to B's folder IDs inside A's create/move/upload/folder-path requests.
- Browser e2e `e2e/folder_upload_e2e.py` with `e2e/make_folder_fixture.py` (nested "Kurs": 21
  videos in mp4/mov/mkv/webm/avi on 3 levels incl. a 20.6 MB file, 6 non-video files), run in
  **Chrome, Firefox and WebKit: 15/15 checks each** — destination folder made in the UI; folder
  picker; 6 non-video files skipped; the 20 MB file's 2nd chunk refused, page reloaded → it waits
  for the file, resume note shown (and hidden before); same folder chosen again → resumed at
  offset 8 388 608 (not 0), no video created twice; folder tree and titles read back through the
  UI equal the fixture; non-video names absent; duplicate → keep both → "(2)", skip → unchanged;
  uploads transcode to ready; no console/CSP errors (WebKit: Playwright's screenshot tool injects
  a `<style>` that the CSP refuses — counted apart, the app produces none; a WebKit run without
  screenshots had zero console errors).
- Found and fixed on the way: tus `Location` used `PUBLIC_BASE_URL`, so uploads from the https
  listener (WebKit) were blocked by `connect-src 'self'` — now relative/request-based, with a
  regression test (`TestUploadLocationFollowsRequestOrigin`); the `[hidden]` resume note was
  always visible (`.flash` display) — fixed and asserted; mobile icon-only page actions hid their
  text from screen readers (`display:none`) — now visually hidden, and the label check counts only
  rendered text; Grafana links hidden from tenant users (tested).

### Phase 12 — Done when (verified 2026-12-01)
| Criterion | Evidence |
|---|---|
| Design approved and applied to all pages; sidebar on desktop and mobile; both themes | approved round 3; `e2e/admin_shots.py` **111/111 checks**, 100 screenshots in `docs/admin-screenshots/v2/` (every page × desktop/mobile × light/dark, role views, drawer, collapsed sidebar, English): no horizontal scroll, images sized/loaded, 3D icons never upscaled, every control labelled, 26 colour pairs ≥ 4.5:1 per page, theme per user, no console errors |
| Role matrix, cross-tenant, IDOR, invite tests pass | `TestRoleMatrix` (41 routes — all non-public ones except logout — × 5 users), `TestIDORCrossTenant`, `TestInvites`, `TestLastAdminAndSelfProtection`, `TestUserManagementAndAudit`, `TestFolders` — `make test-integration`: all 12 packages ok |
| tests, lint, govulncheck, Trivy (no HIGH/CRITICAL) | `make test-integration` ok, `make lint` 0 issues, `make security`: govulncheck "No vulnerabilities found"; Trivy 0.76.2 HIGH/CRITICAL on the api and worker images (alpine 3.24.4 packages, api/worker/mediactl binaries): **0** |
| Nested folder (≥20 videos + non-video files) uploads in Chrome, Firefox, WebKit; structure kept; titles = file names; non-videos skipped; interrupted upload resumes after reload | `e2e/folder_upload_e2e.py` 15/15 in each browser (above); screenshots `docs/admin-screenshots/v2/e2e/` |
| Updated screenshots of every page | `docs/admin-screenshots/v2/` (index in `docs/admin-screenshots/README.md`) |
| New ADR; evidence in PROGRESS | `docs/adr/0011-admin-v2-roles-folders.md`; this section |

### Follow-up: "Upload here" and destination picker (2026-12-01)
- Folder view: **"Shu yerga yuklash" / "Upload here"** (shown only with the upload permission:
  platform_admin, tenant_admin, tenant_editor) opens `/admin/upload?tenant=…&folder=…`; files go
  into that folder and dropped/picked folders are recreated underneath it.
- Upload page: destination folder picker (default: the folder you came from, else the root), a
  "Files go to: Tenant / path" line and an "Open folder" link that follow the picker. The
  platform admin's tenant switch is its own form, so it no longer drags the old folder along
  (which used to switch the tenant back).
- A destination folder outside the user's tenant, unknown or malformed now answers **404**
  (before: silent fallback to the root); the folder decides the tenant even if `?tenant=` names
  another one.
- Tests: `TestUploadHere` — link shown for platform/tenant admin/editor, not for viewers;
  preselection and destination line; viewer 403 on the page and on create; cross-tenant,
  unknown and malformed destination → 404 (A's admin/editor on B's folder, B's admin on A's
  folder, for the page, upload create and folder paths); folder upload lands under the
  destination with structure kept; forged `tenant_id` next to a folder ignored. All packages ok,
  lint 0 issues.
- Browser: `e2e/folder_upload_e2e.py` now starts from the folder view's "Upload here" button —
  **16/16 checks in Chrome, Firefox and WebKit** (destination preselected, nested folder of 21
  videos + 6 other files, structure, titles, skips, resume after reload at offset 8 388 608,
  duplicates, transcoding, no console errors).
- Screenshots retaken: `docs/admin-screenshots/v2/` — 113/113 design checks, 101 files (the
  mobile queue header now wraps its buttons below the title); `v2/e2e/` updated. Temporary
  accounts used for the runs were deleted afterwards.

### Follow-up: "Test links" on the video page (2026-12-01)
- Video page box **"Test havolalar" / "Test links"** for ready (not deleted) videos: TTL selector
  5 min / 1 h / 24 h, buttons **"Copy embed URL"** and **"Copy HLS URL"**. Each click asks the
  server for a fresh token, copies the URL (Safari-safe `ClipboardItem` with a promise; falls
  back to selecting the URL in a read-only field) and shows the expiry (Tashkent time). Without
  JavaScript the form posts and the page is re-rendered with the link.
- `POST /admin/videos/{id}/test-link` behind a new permission **`links`** (platform_admin,
  tenant_admin, tenant_editor; viewers 403). The video is loaded and checked against the session's
  scope (other tenant → 404); the token's tenant is the video's own, form values are never used.
  TTL must be exactly 300 / 3600 / 86400 s (400 otherwise); not ready or deleted → 409. Embed
  tokens are the same `met.` tokens as the API's playback-token endpoint (watermark
  `test:<email>`); HLS links are the same nginx `secure_link` URLs. Base URL = `PUBLIC_BASE_URL`.
- Audit: every generation writes `video.test_link` with the video's tenant, the user and IP;
  details = kind, ttl_seconds, expires_at — never the token or URL. Rate limit per user: 20 in a
  row, then 1 every 6 s (429).
- Tests: `TestTestLinks` — box visible only to editor/admin/platform and only for ready videos;
  embed token verifies, carries the video's tenant (forged `tenant`/`tenant_id` ignored), expires
  exactly after the TTL, is not an upload token, is fresh per click; HLS URL equals the secure
  link for each TTL; 11 invalid TTL/kind inputs → 400 and not audited; viewer 403; cross-tenant
  404 in both directions and for unknown ids, not audited; platform admin on tenant B gets B's
  tenant in the token; not ready / deleted → 409; audit rows (tenant, admin, IP, exact details,
  no token) and tenant B's admin cannot see A's entries; no-JS page render with `no-store`; rate
  limit per user without affecting others. `TestTestLinkPublicBase` (PUBLIC_BASE_URL used),
  `TestTestViewer`, `TestValidTestLinkTTL`; route added to `TestRoleMatrix` and
  `TestIDORCrossTenant`.
- Browser: `e2e/test_links_e2e.py` against the running stack — **Chrome 19/19, Firefox 18/18,
  WebKit 18/18** (copy succeeded in all three; Chrome also reads the clipboard back; expiry
  ≈ now + TTL; the embed URL plays signed out; nginx serves the HLS playlist; tampered token and
  stretched expiry refused (403); new link per click; audit rows; no console errors).
- Screenshots: `docs/admin-screenshots/v2/` retaken — 125/125 design checks, new
  `{desktop,mobile}-{light,dark}-video-test-link.png` and `desktop-*-tenant-admin-video.png`
  (box shown) next to `desktop-*-viewer-video.png` (box hidden); `v2/e2e/test-links-*.png`.
- Also fixed: primary buttons flashed pale on hover (the gradient vanished while the hover colour
  faded in from transparent); the hover colour now sits under the gradient.
- Temporary accounts used for the runs were deleted afterwards.

## Phase 13 — Multi-language audio and subtitles

### Plan
**Packaging.** New transcodes publish video and audio separately: video renditions are encoded
once without audio (`360p/…`), every source audio stream is encoded once to AAC-LC 128 kb/s
stereo into its own HLS fMP4 rendition (`audio/<dir>/…`), and the master playlist links them with
`EXT-X-MEDIA TYPE=AUDIO,GROUP-ID="aud"` (one group shared by all variants). Subtitles are
segmented WebVTT (`subs/<dir>/index.m3u8` + `seg_NNNNN.vtt`, `EXT-X-MEDIA TYPE=SUBTITLES`).
Every new or changed track gets a fresh random directory name (segments are cached `immutable`
for a year); replaced directories are deleted later by the maintenance job. Videos transcoded
before this phase keep their muxed audio (`videos.audio_layout = 'muxed'`); they get subtitles,
and extra audio languages need a one-time re-transcode (explicit error, documented).

**Data.** Migration: `audio_tracks` and `subtitle_tracks` (tenant-scoped with composite FKs,
language, label, default/forced flags, offset, status, storage dir, one default per video by
partial unique index, unique label per video), `videos.audio_layout`, `videos.ignored_streams`,
`track_garbage` (directories to delete after a grace period).

**Code.**
- `internal/lang`: ISO 639-1/639-2 mapping, endonyms (Oʻzbekcha, Русский, English, …), sidecar
  suffix parsing.
- `internal/subtitle`: encoding detection (UTF-8, UTF-8 BOM, UTF-16 LE/BE, Windows-1251
  fallback), SRT and WebVTT parsers with line-numbered errors, cue sanitizer (only `b`/`i`/`u`,
  entities re-escaped, `script`/`style` content dropped), offset, HLS segmentation.
- `internal/tracks`: track service (CRUD, validation, events) and the master playlist writer
  shared by api and worker, serialised per video with a transaction-level advisory lock.
- Worker: probe lists every audio/subtitle stream; audio tracks encoded before the first video
  rendition (fast publish still works); text subtitle streams extracted and sanitised;
  image-based ones recorded as ignored with a reason; new job `audio_track` for uploaded audio
  (ffprobe, duration ±1 s check, AAC encode) — never a video transcode.
- API: `GET /v1/videos/{id}/tracks`, subtitles add/replace/patch/delete, audio track
  create (returns a tus upload token scoped to the track)/patch/delete; tus accepts uploads
  for audio tracks; webhook `video.tracks_updated`.
- nginx: allow `audio/…` and `subs/…` file names, `text/vtt`.
- Admin: "Til va subtitrlar" tab on the video page (list, upload, replace, rename, offset,
  default, forced, delete, language for untagged audio, add audio); viewers read-only;
  routes in the role matrix and IDOR tests. Folder upload matches sidecars
  (`name.uz.srt`, `name.ru.vtt`, `name.ru.m4a`) and shows matches before starting.
- Player: audio and subtitle menus (buttons + `role=menu` with arrow keys/Escape), endonym
  labels, default from video or browser language, choice remembered in `localStorage`
  (try/catch); cues rendered in an overlay above the watermark, also in the iOS pseudo
  fullscreen.

**Tests.** Unit (encodings, Uzbek characters, malicious SRT, line-numbered errors, offsets,
segmentation, master playlist, sidecar matching), integration (tracks service, API and admin
routes, role matrix/IDOR, "no transcode job" on subtitle add, audio duration check, worker with
a real 2-language source), Playwright in Chrome/Firefox/WebKit (audio switch, subtitles, iPhone
emulation), screenshots, ADR 0012.

### Done when
- See docs/ROADMAP.md, 13-bosqich.

### Evidence (2026-12-01)
- **Packaging** (`internal/transcode`, `internal/tracks`): new videos get video-only renditions and
  one AAC rendition per source audio stream (`audio/<dir>/`), master with
  `EXT-X-MEDIA TYPE=AUDIO,GROUP-ID="aud"` and `TYPE=SUBTITLES,GROUP-ID="subs"`; text subtitle
  streams (subrip, mov_text, webvtt, ass) extracted and sanitised, image-based ones recorded with a
  reason. On the dev stack `sample_multilang.mp4` produced `uz` (default) + `ru` audio and an
  English subtitle; nginx serves `audio/…` and `subs/…` (`text/vtt`) and nothing else new.
- **Subtitle input** (`internal/subtitle`): UTF-8, UTF-8 BOM, UTF-16 LE/BE (± BOM), Windows-1251;
  Uzbek oʻ/gʻ/ʼ (U+02BB/U+02BC) and Cyrillic ў/қ/ғ kept; parse errors with line numbers; only
  balanced `b/i/u`, script/style content dropped, entities re-escaped (`TestSanitizeMaliciousSRT`,
  `TestEncodings`, `TestUzbekCharactersPreserved`, `TestParseErrorsHaveLineNumbers`).
- **No re-transcode**: `TestTracksAPI` (river_job has 0 `transcode` jobs after subtitle adds,
  patches, replace and an audio upload), `TestTracksTab` (job recorder has no transcode for the
  video), `TestMultiLanguageSource` (an uploaded `kk` audio adds a rendition and changes the
  master; the transcode job count is unchanged; a 12 s file on an 8 s video fails with "may differ
  by at most 1 second").
- **API / webhooks**: `GET /v1/videos/{id}/tracks`, subtitles POST/PATCH/PUT file/DELETE, audio
  POST (track-scoped tus token)/PATCH/DELETE; `video.tracks_updated` deliveries with the track
  lists; other tenants' IDs → 404 (`TestTracksAPI`). Guide: `docs/tracks.md`.
- **Admin**: "Til va subtitrlar" tab; routes need `edit`; added to `TestRoleMatrix` (49 routes,
  a fresh track per role) and `TestIDORCrossTenant` (B's video, and A's video with B's track);
  `TestTracksTab` covers every form per role, Windows-1251, the malicious file, parse error with
  the line, audit entries with the tenant.
- **Folder upload auto-matching** — `e2e/sidecar_upload_e2e.py` (fixture
  `e2e/make_sidecar_fixture.py`): **9/9 in Chrome, Firefox and WebKit** — `1-dars.uz.srt`,
  `1-dars.ru.srt` (Windows-1251), `1-dars.ru.m4a`, `2-dars.uz.vtt` matched and shown with their
  videos before they upload; `3-dars.uz.srt` (no video), `izoh.srt` (no language),
  `1-dars.xx.srt` (unknown language), `readme.txt` skipped with reasons; the tracks tab shows uz/ru
  subtitles and the ru audio becomes ready.
- **Player** — `e2e/multilang_e2e.py`: **Chrome 19/19, Firefox 18/18, WebKit 21/21**: menus by
  keyboard (arrows, Enter, Escape returns focus); after switching to `ru` the audio buffer is fed
  from the ru rendition and playback continues; the played tone changes 441 Hz → 662 Hz (Web
  Audio) in Chrome and WebKit — Firefox has no audio device in the headless container
  (AudioContext stays suspended), so there the switch is verified at the buffer level; Uzbek
  (UTF-8), Russian (Windows-1251) and the sanitised Kazakh file render as cues above the
  watermark (z-index 3 vs 2), no native double rendering, no script/img/iframe, `window.__xss`
  untouched; the choice survives a reload; a `ru-RU` browser gets Russian audio; WebKit iPhone 13
  emulation: pseudo fullscreen, subtitle on screen above the watermark.
- **Regression**: `folder_upload_e2e.py` 16/16 and `test_links_e2e.py` 19/18/18 in Chrome/Firefox/
  WebKit; `admin_shots.py` 145/145 checks, 125 screenshots in `docs/admin-screenshots/v2/` (new:
  `*-video-tracks*`, `*-video-multilang`, `*-video-audio-menu`, `desktop-*-viewer-video-tracks`)
  and `v2/e2e/` (player menus/subtitles/iPhone, sidecar queue and tracks tab per browser).
- `make test-integration`: all 15 packages ok; lint 0 issues; govulncheck: no vulnerabilities.
- CSP: `media-src` gained `data:` (hls.js 1.7's empty `<track src="data:,WEBVTT">`); scripts and
  styles unchanged. Decisions: `docs/adr/0012-multilang-audio-subtitles.md`.

### Done when (verified 2026-12-01)
| Criterion | Evidence |
|---|---|
| 2-language source plays with a working audio switch in Chrome, Firefox, WebKit | `multilang_e2e.py` ×3 (tone 441→662 Hz in Chrome/WebKit; buffer + playback in all three) |
| UTF-8 and Windows-1251 (Russian) SRT and an Uzbek file with oʻ/gʻ display correctly | unit tests + player e2e ×3 (cue text compared) |
| Malicious SRT with `<script>` is sanitized (test) | `TestSanitizeMaliciousSRT`, `TestTracksAPI`, player e2e |
| Folder upload auto-attaches uz/ru subtitles | `sidecar_upload_e2e.py` ×3 |
| Adding a subtitle does not re-transcode (no transcode job) | `TestTracksAPI`, `TestTracksTab`, `TestMultiLanguageSource` |
| Subtitles visible in iOS (WebKit) fullscreen emulation | `multilang_e2e.py` WebKit iPhone 13 check + screenshot |
| Screenshots updated | `docs/admin-screenshots/v2/` and `v2/e2e/` |
| ADR written | `docs/adr/0012-multilang-audio-subtitles.md` |

---

## Phase 14 — Kinescope-compatible API (VOD core) + importer

### Contract (done 2026-12-01)
`docs/kinescope-compat/contract.md`, written only from docs.kinescope.com (18 pages, each section
tagged with its URL). There is no public OpenAPI file, so `kinescope-compat.yaml` will be written
by hand from the contract. Findings that shape the plan:
- Tokens are plain UUIDs (no prefix) → separate hashed lookup table, not our `api_keys.prefix`.
- IDs come as UUID, UUID without dashes, or 22-char base58 (error 400301); imported videos may
  also have a numeric `short_id` used in old play links → alias table.
- Upload step 2 (the returned endpoint) carries **no token**: the URL is the capability.
- Kinescope webhooks are **unsigned** and use HTTP Basic (`login`/`password`); our HMAC headers
  are added on top.
- The iframe ↔ script `postMessage` protocol is undocumented → our IFrame API script and our
  embed page speak our own protocol; customers switch the script URL too.
- `hls_link` must stay short-lived and signed (our rule) — documented deviation.
- 8 open points need a real account (§16 of the contract) — owner item, see below.

### Plan
**Part 1 — spec and test harness.** `docs/kinescope-compat/kinescope-compat.yaml` (OpenAPI 3.1,
every in-scope endpoint, envelopes, error schema, 501 list). Contract tests in
`internal/kinescopecompat/contract_test.go`: table-driven, each in-scope endpoint called against a
real Postgres; responses validated against the YAML (decision D3) plus exact checks for envelope,
status codes and error codes.

**Part 2 — data and auth.** One migration:
- `folders.kind` (`folder` | `project`, projects only at the root) + `privacy_type`,
  `privacy_domains` on projects and videos (D1);
- `videos`: `description`, `subtitle`, `tags`, `version`, `privacy_type`, `privacy_domains`;
- `posters` (tenant-scoped, many per video, one `active` by partial unique index; the existing
  auto poster becomes the first row);
- `compat_tokens` (tenant, sha256 of the UUID token, scopes `read`/`write`/`delete`, created_at,
  last_used_at, revoked_at) — issued by `mediactl apikey create --compat` and in the admin Keys page;
- `id_aliases` (kind, alias text, target UUID; globally unique so embed links stay unambiguous);
- `webhook_endpoints`: `format` (`native` | `compat`), `name`, `basic_login`,
  `basic_password_enc` (AES-GCM like the secret).
Auth middleware: Bearer UUID → constant-time hash compare → tenant + scopes; Kinescope error codes
100101/100102/100103.

**Part 3 — API host (`COMPAT_API_HOST`).** `internal/kinescopecompat` with chi routes for projects,
folders, videos (list/get/patch/move/delete), subtitles, posters, privacy domains, webhooks; an
ID parser (UUID / no-dash / base58 / alias); `order` parser; envelope + error writer; status
mapping (contract §7.1); 501501 table for out-of-scope paths. Handlers only translate: all writes
go through `internal/video`, `internal/tracks`, folder and webhook services (small additions there
where a field is new — e.g. move, tags, privacy). Rate limits and the role check reuse our
middleware. `media.update.status` is published by a compat formatter on the existing webhook
publisher (same retries, plus Basic auth).

**Part 4 — uploader host (`COMPAT_UPLOADER_HOST`).** `/v2/init` → creates the video (status
`pending`) and a 24 h single-use upload ID; `/v2/upload/<id>` → tusd (HEAD/PATCH) and plain POST,
no token; `/v2/video` with raw body, `X-Video-URL` (SSRF-safe fetcher: public IPs only after DNS,
no private redirects, size/time limits; YouTube → 501) and `X-Replace-Video-ID`; `/v2/poster`
(URL through the same fetcher). **Replace** is new for us: the worker transcodes into a new
version directory, the old renditions keep playing, the master playlist switches atomically when
the new 360p is ready, old directories go to `track_garbage`; 409322 while a replace runs.

**Part 5 — player host (`COMPAT_PLAYER_HOST`, `COMPAT_PLAYER_SCRIPT_HOST`).** `/embed/<id>` and
`/<id>` reuse our embed page with a query-parameter adapter (contract §12.2, incl. `seek`/
`duration` fragments, `t`, `quality`, `texttrack`, `audiotrack`, `no_poster`, `background`);
`/<id>/poster…` paths; frame-ancestors from video → project → tenant (contract §10).
`/latest/iframe.player.js`: new from-scratch script (factory, `create`, all methods/events in §12.3,
`?auto` + `?enableIframeApi`), our own versioned `postMessage` protocol with origin checks.
No Kinescope name, logo or text in any UI. Demo page `examples/kinescope-client/iframe-demo.html`;
Playwright in Chrome, Firefox, WebKit (create, play/pause/seek, events order, fragment params,
two players with auto-connect, destroy).

**Part 6 — importer (`mediactl import kinescope`).** `internal/kinescopeimport`: client for the
documented read endpoints (projects, folders, videos, subtitles, posters) with a token-bucket
limiter (default 5 req/s, below the published 10), retries per contract §4; plan → apply.
`--dry-run` is the default (prints what would be imported and every collision); `--apply` runs.
State in an `import_runs` / `import_items` table (resumable, idempotent: a finished item is
skipped). Source: `assets[quality=original].download_link`, else the best rendition, else the
item is listed as "not downloadable". IDs: projects/folders/videos/subtitles/posters keep their
UUIDs; base58 forms and `short_id` become aliases; any ID that already exists in another tenant
(or same tenant with different content) → stop before writing anything. Final report
(imported / skipped / failed with reasons) printed and saved as JSON. Tested against a mock
Kinescope server (`httptest`) built from the contract, incl. 429/5xx, missing download links,
collisions, resume after kill.

**Part 7 — proof and docs.** `examples/kinescope-client/`: curl scripts and a small Go client
written only from the Kinescope docs (base URL + token from env), run against our compat hosts in
an integration test; role/tenant/IDOR matrix extended to every compat route (foreign IDs → 400404,
read-only token → 100103); `docs/kinescope-compat/README.md` (setup, hosts, deviations);
ADR 0013; screenshots of the demo page.

Order: 1 → 2 → 3 → 4 → 5 → 6 → 7, one commit per logical change, `make test` + lint before each.

### Decisions (approved by the owner, 2026-12-01)
- **D1** project = root-level folder with `kind='project'`; tenant-root items appear in a virtual
  "Default" project (UUIDv5 of the tenant).
- **D2** fast publish reports `done` with `progress` < 100; per-tenant `compat_strict_done`
  (default off) reports `processing` until every quality is ready. Both documented and tested.
- **D3** `github.com/getkin/kin-openapi` as a test-only dependency, exact version pinned.
- **D4** `onKinescopeIframeAPIReady` only as a JS identifier, implemented from scratch; no
  Kinescope code, assets or UI text.
- **D5** deleting a non-empty project/folder → 409, listed as a difference.
- **D6 (owner change)** per-tenant `compat_stable_hls_link` (default off): when on, `hls_link` is
  `https://<player-host>/<video_id>/master.m3u8`, answering 302 to a freshly signed URL on every
  request (privacy/referer checks where possible, rate-limited, logged); when off, the
  short-lived signed link. Trade-off in ADR 0013 and contract §7.2/§15; both modes tested.
  Part 2 adds both settings to `tenants`; Part 5 serves the stable link.

### Owner items (new)
- Item 21 under "Needs Jaloliddin": a Kinescope test account or a customer's read-only token.

### Done when
- See docs/ROADMAP.md, 14-bosqich.

### Evidence — Part 1: spec and test harness (2026-12-01)
- `docs/kinescope-compat/kinescope-compat.yaml`: OpenAPI 3.0.3, 47 operations on three hosts
  (API 34, uploader 6, player 7), each with `x-source` (docs.kinescope.com URL) and `x-contract`
  (section of contract.md); strict response schemas (`additionalProperties: false`); 25
  out-of-scope endpoints in `x-out-of-scope` (→ 501 / 501501); webhook payload schema
  `MediaUpdateStatusEvent`; our extensions marked `x-extension` (stable `master.m3u8`, webhook
  `secret`, `short_id`).
- `internal/kinescopecompat/contracttest`: loads and validates the YAML once, validates a
  response for an operationId (status must be listed, headers, content type, JSON body against the
  schema; HTML/JS/images: content type only), validates named schemas (webhook payloads), and
  `Missing()` for the per-operation coverage check that Parts 3–5 will enforce.
- Self-tests: contract valid; every operation has a docs source and a contract section; every
  authenticated operation documents 401 and uses the Kinescope error envelope; out-of-scope list
  well-formed; validator rejects a missing field, an extra field, a wrong type, a status outside
  the enum, progress > 100, an undocumented status code, a list without `meta`, `DESC`, a string
  error code, a plain-text 404, `success:false`, JSON for an HTML page, and a cacheable stable-HLS
  redirect; webhook payload checks (wrong event, `ready`, extra field).
- `github.com/getkin/kin-openapi v0.153.0` (released 2026-11-07), marked test-only in go.mod;
  `TestNotLinkedIntoCommands` fails if any `cmd/...` binary depends on it or on `contracttest`.
- `make test` ok, `make lint` 0 issues, govulncheck: no vulnerabilities.

### Evidence — Part 2: data and auth (2026-12-01)
- Migration `00009_kinescope_compat.sql` (additive; Down removes exactly what Up adds):
  tenant switches `compat_strict_done` / `compat_stable_hls_link` (default off); `folders.kind`
  (`project` only at the root, privacy only on projects, both CHECKed); video `description`,
  `subtitle`, `tags`, `version`, `privacy_type` (NULL = inherit), `privacy_domains`;
  `subtitle_tracks.position`; `posters` (tenant-scoped composite FK, one active per video by partial
  unique index, active ⇒ done; backfilled from `has_poster`, and the worker's poster is recorded
  through `video.Service.SetPoster` in the same transaction); `compat_tokens` (SHA-256 only,
  32-byte CHECK, unique hash, scopes ⊂ read/write/delete); `video_public_ids` (every video id —
  registered by an AFTER INSERT trigger — and every alias share **one primary key**, so an alias
  can never equal another video's id or alias in any tenant, and a new video can never take an
  aliased id; soft-deleted videos keep theirs; alias must point at a video of its own tenant);
  `privacy_domains` (stable ids for the tenant's allowed domains, kept in step by a trigger on
  `tenants.allowed_domains`: new → row, removed → archived, re-added → same row un-archived; the
  embed CSP still reads `allowed_domains`, so existing code is unchanged); webhook `format`,
  `name`, `basic_login`, `basic_password_enc` (Basic auth only on `compat` endpoints, CHECKed).
- Basic-auth passwords: `Sealer.SealBasicPassword` — AES-256-GCM with WEBHOOK_ENCRYPTION_KEY and
  associated data `webhook-basic-auth:<tenant>` (cannot be opened as a signing secret or for
  another tenant). Never returned after creation (enforced in Part 3 handlers).
- Compat tokens (`internal/auth/compattoken.go`): random v4 UUID, shown once, SHA-256 stored,
  lookup by hash + constant-time compare (dummy compare on miss), revoked → 401, scopes, tenant
  from the token only, `last_used_at` (throttled to once a minute). Issued/revoked with
  `mediactl compat-token create|list|revoke` and on the admin API keys page ("Compatibility API
  tokens" — no third-party name in the UI); `mediactl tenant set-compat` and a tenant-page form
  for the two switches. Every create/revoke/switch change is in the audit log (panel: the admin;
  CLI: `mediactl (cli: <os user>)`). Plan change: a separate `compat-token` command instead of
  `apikey create --compat` (clearer; no new decision).
- Tests: `internal/db/compat_integration_test.go` (alias collisions: same alias in another tenant,
  same tenant/other video, alias = another tenant's video id, alias = own-tenant video id, new
  video with an aliased id, malformed alias, cross-tenant alias FK, soft-deleted ids stay
  reserved; privacy-domain sync incl. case-insensitive re-add keeping the id; posters one-active,
  active⇒done, cross-tenant FK, idempotent auto poster; nested project and privacy-on-folder
  rejected; token hash/scopes CHECKs and uniqueness; Basic auth only on compat webhooks);
  `internal/auth/compattoken_test.go`; `TestSealBasicPassword`; admin role matrix + IDOR extended
  (`POST /admin/apikeys/compat`, `/apikeys/compat/{id}/revoke`, `/tenants/{id}/compat`; a tenant
  admin cannot create a token in another tenant or touch B's token/settings); admin lifecycle test
  (token shown once, works with its scopes, only the hash in the table, revoked → rejected, both
  actions audited with the tenant).
- **Up → down → up on a copy of the dev database** (`pg_dump | pg_restore` into
  `media_migcopy`: 3 tenants, 483 videos of which 116 live / 115 ready, 489 renditions, 89 audio
  and 24 subtitle tracks, 51 folders, 449 webhook deliveries, 800 audit rows). For each stage a
  local API (main binary at v8, branch binary at v9) served a playback fingerprint of every live
  video: native `GET /v1/videos/{id}`, `/tracks`, `POST /playback-token`, the embed page (status,
  CSP, body with tokens scrubbed) and the signed master + first variant playlist **through the
  running dev nginx**. Results: v8 → up → down → up all **115/115 played**; fingerprints A = B = C = D;
  row counts of all 19 existing tables unchanged at every stage; schema after down identical to
  before (pg_dump `-s`, ignoring its random `\restrict` line); after up: 459 posters = 459 videos
  with `has_poster`, 483 public ids = 483 videos, 7 privacy domains = 7 allowed domains. The copy
  database was dropped afterwards; the real dev database was not touched.
- `make test-integration` equivalent (`go test -race -p 1 ./...` with Postgres): all packages ok;
  `make lint` 0 issues; govulncheck: no vulnerabilities.

### Evidence — Part 3: API host (2026-12-02)
- `internal/kinescopecompat` (`NewAPI`): all 34 API-host operations of the contract — projects,
  folders, videos (list with `page`/`per_page`/`order`/`project_id`/`folder_id`/`status[]`/
  `video_ids[]`/`q`, get, PATCH, move, delete), subtitles (multipart add, list, get, update,
  reorder, delete), posters (list, by time, get, set active, delete), privacy domains, webhooks;
  25 out-of-scope paths → 501 / 501501; unknown → 404 / 400404; Kinescope envelopes and error
  codes (100101/100102/100103, 400101/400102, 400216, 400236, 400301/400302, 400400, 400404,
  400405, 500500 with `path` and `timestamp`). Mounted by host (`COMPAT_API_HOST`; also
  `COMPAT_UPLOADER_HOST`, `COMPAT_PLAYER_HOST`, `COMPAT_PLAYER_SCRIPT_HOST` in config, validated)
  through `httpapi.hostSwitch`, so compat requests never reach native routes and vice versa.
- No duplicated business logic: folder rules moved to `internal/folder` (admin uses it too);
  new service methods where a field was new — `video.Service.Move`/`UpdateDetails`,
  `tracks.Service.ReorderSubtitles`/`FullVTTKey`; the handlers only translate. Projects are root
  folders (D1) plus the virtual "Default" project; non-empty project/folder delete → 409 (D5).
- Status: `kinescopecompat/kstatus` (contract §7.1) used by the views, the list filter (SQL per
  status, both modes) and the webhook publisher. Every state transition now also publishes the
  internal `video.status_changed` (not subscribable by native endpoints); the publisher turns it
  into `media.update.status` for `compat` endpoints only when the mapped status changes (strict
  mode: no `done` on partial → `done` only when every quality is ready). Native endpoints get only
  native envelopes; compat endpoints only the Kinescope payload, with HTTP Basic auth (sealed
  password, decrypted per request) **plus** our signature headers.
- `hls_link`: signed short-lived by default, `https://<player-host>/<id>/master.m3u8` with
  `compat_stable_hls_link` (served in Part 5); empty while not playable.
- Posters: new job `poster` (`transcode.PosterWorker`): the frame at `from_time` comes from the
  best ready rendition — only `init.mp4` + the one segment that contains the time are copied out
  of storage (`SegmentAt` parses the media playlist, file names only); beyond the end →
  permanent error. Extra posters live at `videos/<id>/posters/<poster>.jpg`; subtitles get a
  whole-track `all.vtt`; the nginx HLS location allows both names (still signed).
- Security: UUID Bearer tokens with read/write/delete scopes by method; failed authentications
  limited per IP, requests per token (429 + `Retry-After`); tenant only from the token; another
  tenant's ids (any form, incl. aliases) → 404; webhook passwords never returned (`<REDACTED>`),
  signing secret shown once; webhook URLs through the existing SSRF validation; JSON bodies
  ≤ 1 MB, subtitle uploads ≤ 10 MB; list SQL built from a whitelist only.
- Tests (real Postgres): `TestContractAPIHost` calls every API-host operation (success and error
  cases, 55 calls) and validates each response against the OpenAPI file; `TestContractCoverage`
  fails if an operation has no contract test (13 uploader/player operations pending for Parts
  4–5); `TestContractOutOfScope` (every `x-out-of-scope` API entry → 501501); `TestAuthAndScopes`;
  `TestRateLimits`; `TestTenantIsolation` (29 routes with tenant B's token on A's ids incl. a numeric
  alias → 404, B's lists show nothing of A, nothing of A changes); `TestStatusMapping` (8 states ×
  both modes, list filter for all 7 statuses, progress); `TestHLSLinkModes`;
  `TestIdentifierForms` (dashed, upper-case, undashed, base58, numeric and base58 aliases,
  400301/400302, other tenant's alias); `TestCompatStatusWebhook` (full lifecycle in both modes,
  error message, no cross-format deliveries); `TestCompatDeliveryBasicAuth`; `TestFramePoster`
  (real ffmpeg, source deleted first); `TestHostSwitch`; `kstatus` unit tests.
- `go test -race -p 1 ./...` with Postgres: all packages ok; `make lint` 0 issues.

### Evidence — Part 4: uploader host (2026-12-02)
- `kinescopecompat.NewUploader` on `COMPAT_UPLOADER_HOST`: `/v2/init` (types video/replace;
  attachment and preview → 501), `/v2/upload/<id>` (tus HEAD/PATCH/OPTIONS through a second tusd
  instance on the same upload store, or one plain POST; no token — the endpoint id is a random
  capability, 24 h, single use, rate-limited per IP; expired/finished/unknown → 404),
  `/v2/video` (raw body with `Content-Length`, `X-Video-URL`, `X-Replace-Video-ID`; `X-Video-Trim`
  and YouTube links → 501), `/v2/poster` (`X-Video-ID` + `X-Poster-URL`), `/additional-material`
  → 501. Every new upload ends in `video.Service.BeginUpload/CompleteUpload`, i.e. the native
  pipeline (limits, quota, ffprobe validation, transcode).
- Migration `00010_compat_uploads.sql` (additive, reversible): `compat_uploads`,
  `video_replacements` (one per video → 409322), `posters.source_url`.
- `internal/fetch`: SSRF-safe downloads (http/https only, no credentials, YouTube refused,
  non-public addresses refused at dial time after DNS — also on each of at most 5 redirects —,
  header timeout, size limit while streaming); images re-encoded to JPEG (≤ 10 MB, ≤ 8192 px).
- New jobs: `url_import` (`ImportWorker`: download → upload key → BeginUpload/CompleteUpload, or
  → replace), `replace` (`ReplaceWorker`: probe/validate, encode the ladder into `v<N>/…` with
  muxed audio, then `tracks.FinishReplace` switches renditions, version, master, subtitles in one
  transaction and schedules the old directories for removal; `AbortReplace` on failure),
  `poster` gained the URL source. Rendition directories are versioned
  (`storage.RenditionDir`; version 0 = the existing layout, so nothing changes for existing
  videos); nginx accepts `v<N>/` prefixes.
- Tests: `TestContractUploaderHost` (all 6 uploader operations against the contract: tus in two
  chunks with resume offset and a wrong-offset 409, finished endpoint 404, plain POST once, init
  errors 400/413/501, raw body, URL import job, YouTube/trim 501, bad URL 400, replace 200 and
  409322, tus replace, poster by URL, auth/read-only/cross-tenant, uploader out-of-scope list);
  `TestUploadEndpointExpires`; `fetch` unit tests (validation table incl. metadata IP, DNS name
  pointing at loopback, redirect to a private address, declared and streamed size limits, HTML
  as image, trailing bytes dropped by re-encoding); `TestURLImport` and `TestReplace` with real
  ffmpeg (import → ready; 404 source → error with reason; corrupt replacement → video unchanged,
  `error` status webhook; good replacement → version 1, muxed, master points at `v1/`, old
  renditions kept until the grace period, `done` status webhook). Coverage: only the 7 player
  operations are still pending.
- `go test -race -p 1 ./...` with Postgres: all packages ok; `make lint` 0 issues.

### Decisions (owner, 2026-12-02)
- Replacement limits (muxed audio, refused with uploaded audio languages, only `done` videos):
  accepted, documented as differences.
- **D7** per-tenant `compat_tokenless_embed`, default off, platform admin only, audited. MyRobo
  (the first compat customer) will have it on during the pilot. Token-less views have no viewer
  watermark: tenant name/logo instead — a documented security difference.
- **D8** Kinescope semantics: with the switch on, `anywhere` plays directly and in any page; a
  domain list plays only inside an iframe on those domains (frame-ancestors + Sec-Fetch-Dest /
  Referer), never directly; switch off: nothing plays without a signed token. All combinations
  tested.

### Evidence — Part 5: player host (2026-12-02)
- Migration `00011` (`tenants.compat_tokenless_embed`, default false, reversible); the switch is
  on the tenant page (platform admins only — the route is in the role matrix as "tenants"),
  `mediactl tenant set-compat --tokenless-embed` (flags not given keep their value), audited.
- `kinescopecompat.NewPlayer` on `COMPAT_PLAYER_HOST` (and `COMPAT_PLAYER_SCRIPT_HOST`):
  `/embed/<id>` and `/<id>` (any id form incl. imported aliases) with the D7/D8 gate
  (contract §12.4), the documented query parameters (autoplay, muted, loop, playsinline, preload,
  background, controls, title, t, seek/duration fragment, quality, texttrack, audiotrack,
  no_poster, watermark, transparent, enableIframeApi, …), signed short-lived media, the tenant
  watermark without a token; `/<id>/master.m3u8` (stable `hls_link`, D6: 302 + `no-store`,
  Origin/Referer check, per-IP and per-video limits, logged); poster names → 302 to the signed
  active poster; `/latest/iframe.player.js`.
- Front end, all ours: `web/embed/compat.html` + `compat-player.js` (parameters, versioned
  origin-checked postMessage channel, events) and `iframe-api.js` (`onKinescopeIframeAPIReady`,
  factory `create`/`Events.Created`/on/once/off, all documented player methods and events,
  auto-connect). `player.js` gained only a fullscreen hook. No Kinescope code, assets or UI text.
- Demo page `examples/kinescope-client/iframe-demo.html` (uses only the documented IFrame API).
- Tests: `TestTokenlessMatrix` (switch on/off × anywhere/domains/nowhere × 7 request kinds × both
  page paths, CSP frame-ancestors, watermark, signed token in every combination, token of another
  video); `TestPlayerPageDetails` (parameters → player config, alias id, escaping, poster,
  409/404, script, assets); `TestStableLinkAndPosters` (settings off/on, Origin/Referer, nowhere,
  all poster names); all 47 contract operations now covered (`pendingOps` is empty).
- **Browsers** (`e2e/compat_player_e2e.py` in `localhost/media-e2e`, Chrome, Firefox, WebKit;
  branch API on a copy of the dev database, media from the dev nginx): the 9-case matrix with the
  switch on and off in all three browsers, plus 14 IFrame API checks with the switch on
  (create, Playing/Pause/Seeked/PlaybackRateChange/Destroy events, getCurrentTime/getDuration,
  volume, rate, quality list, playlist item, PiP refused, destroy removes the iframe, factory
  Created, fragment `seek=2&duration=2` → 2.0 s … 4.1 s then paused, auto-connect):
  **96/96 checks passed** (23 × 3 with the switch on, 9 × 3 off). Output in
  `docs/kinescope-compat/e2e-results/`, 36 screenshots in `docs/kinescope-compat/screenshots/`.
- `go test -race -p 1 ./...` with Postgres and `make lint`: see Part 7.

### Evidence — Part 6: importer (2026-12-02)
- `mediactl import kinescope --tenant ID [--apply] [--project ID,…] [--rps 5] [--report f.json]
  [--base-url] [--max-bytes]`; the customer's token only from `KINESCOPE_API_TOKEN`; GET requests
  only; must run where the media storage is mounted (`docker compose exec api mediactl …`).
- `internal/kinescopeimport`: client for the documented read endpoints (projects, folders,
  videos with pagination, video details, subtitles) — Bearer token, at most `--rps` requests per
  second (default 5, below the published 10), 429 → wait ≥ 5 s / Retry-After, 5xx and network
  errors → exponential backoff (5 attempts), other 4xx are not retried.
- Plan first: every project/folder/video id and every alias (numeric `short_id`, numeric or
  non-UUID base58 ids in play/embed links) is checked against existing data; anything taken by
  another tenant or by objects this import did not create → **ErrCollision, nothing is written**
  (also with `--apply`). Dry run is the default: the same report (`would_import`, `skipped`,
  `not_downloadable`) without any write.
- Apply: projects (root folders of kind project, privacy kept), folders (parents first, ids
  kept), videos (ids kept; title, subtitle, description, tags, privacy; aliases; source = the
  `original` asset, else the largest rendition with a `download_link`, through the SSRF-safe
  fetcher, size-limited; then `BeginUpload/CompleteUpload` → the normal transcode), subtitles
  (via `tracks.AddSubtitle`: sanitised, encodings), the active poster (re-encoded JPEG, active).
  State in `import_items` (migration 00012, with `import_runs`): a finished item is never
  imported twice; a failed one is retried on the next run (an already created video in status
  `created` is reused). Videos without a download link are listed separately in the report and
  not created. Report printed and saved (`--report`), and stored in `import_runs.report`.
- Not preserved (documented): subtitle and poster ids (mapped in `import_items`), `created_at`,
  chapters, webhooks, privacy-domain objects, access tokens (issued by us).
- Tests against a mock Kinescope server built from the contract (envelopes, pagination with one
  item per page, 429 with Retry-After, a 500, a wrong token → 401/100102):
  `TestDryRunWritesNothing` (statuses, not-downloadable list, zero rows in 5 tables, no non-GET
  request, retries), `TestApplyResumeAndIdempotence` (first run with a failing download → that
  video failed, others imported with their ids, nesting, privacy, transcode jobs, base58 alias,
  no row for the not-downloadable video; second run → resumed, numeric alias, subtitle and poster;
  third run → 9 skipped, 0 imported, no duplicates, 3 finished runs), `TestCollisionStopsBeforeWriting`
  (4 cases: video id of another tenant, alias of another video, project id used by a folder
  elsewhere, same id in this tenant not from the import), `TestClient` (401 not retried, rate
  limit 3 requests at 2/s ≥ 0.9 s).
- A run against a real Kinescope account is owner item 21.

### Evidence — Part 7: sample client, docs, final checks (2026-12-02)
- `examples/kinescope-client/`: `curl/walkthrough.sh` (bash + curl + jq) and `goclient` (standard
  library only — `TestSampleClientImportsNothingOfOurs` fails if it ever imports this
  repository), both written from the Kinescope docs: projects, folders, single-request upload,
  `/v2/init` + tus in two chunks with HEAD offsets, wait for `done`, PATCH, filtered list, move,
  subtitle add/rename/list, frame poster → active, webhook create/delete (password never echoed),
  clean-up. Configured only by `KINESCOPE_API`, `KINESCOPE_UPLOADER`, `KINESCOPE_TOKEN`.
- Runs: `TestSampleGoClient` (our API + uploader hosts, real River workers and ffmpeg); and both
  clients against live branch binaries (api + worker, hosts `127.0.0.2/3/4:18080`, a token from
  `mediactl compat-token create`, a copy of the dev database): **curl 12/12 steps OK, Go 12/12
  OK** (`docs/kinescope-compat/e2e-results/sample-clients.out`).
- Docs: `docs/adr/0013-kinescope-compatible-api.md` (decisions D1–D8, security trade-offs),
  `docs/kinescope-compat/README.md` (operator setup, customer switch-over table, importer),
  contract differences §15 (21 rows). `COMPAT_*` settings in `docker-compose.yml`,
  `deploy/stack.yml` and `.env.example` (empty = off).
- Role/tenant/IDOR: admin role matrix and IDOR tests cover the new admin routes (Part 2 and the
  D7 switch: platform admins only); every compat API route with another tenant's ids → 404
  (Part 3); uploader: replace and upload into another tenant's video/project refused (Part 4);
  token scopes per method (Part 3).
- **Final up → down → up on a fresh copy of the dev database** (v8, 483 videos, 115 ready):
  up to 12 (00009–00012), down to 8 (4 steps), up to 12 again. Playback fingerprints of all
  live videos (native API, playback token, embed page — with the asset version string scrubbed,
  since `player.js` gained the fullscreen hook — and signed master + variant playlists through the
  dev nginx) **identical at all four stages, 115/115 playing**; row counts of the 19 existing
  tables unchanged; schema after down identical to before. The copies were dropped; the real dev
  database is still at version 8 (the running dev stack was not rebuilt).
- `go test -race -p 1 ./...` with Postgres: all 21 packages ok; `make lint` 0 issues;
  govulncheck: no vulnerabilities.

### Phase 14 — Done when (verified 2026-12-02)
| Criterion | Evidence |
|---|---|
| contract.md with source URLs | `docs/kinescope-compat/contract.md` (18 doc pages, a source per section; open points §16) |
| Contract tests pass for every in-scope endpoint | 47/47 operations validated against `kinescope-compat.yaml`; `TestContractCoverage` has no pending operations |
| Sample client (curl + Go) works against our compat hosts by changing only base URLs and token | `TestSampleGoClient`; live run curl 12/12 + Go 12/12 |
| Embed and IFrame API demo work in Chrome, Firefox, WebKit | `e2e/compat_player_e2e.py`: 96/96 checks (D7/D8 matrix with the switch on and off, 14 IFrame API checks, fragment, auto-connect) |
| Importer tested against a mock Kinescope server (real account later) | `internal/kinescopeimport` tests (dry run, apply/resume/idempotence, 4 collision cases, client); real account = owner item 21 |
| Role/tenant/IDOR tests extended to compat routes | admin role matrix + IDOR (compat tokens, switches), `TestTenantIsolation` (29 routes), uploader cross-tenant cases, scopes |
| ADR written | `docs/adr/0013-kinescope-compatible-api.md` |

---

## Phase 15 — Customer documentation page

### Plan (approved 2026-12-02)
1. `docs/api/openapi.yaml` for every public native endpoint + contract tests with the existing
   harness (generalised to load either spec).
2. `tools/gendocs` (`make docs-html`): reads both specs (kin-openapi — D3 widened to "test and
   build tools only"; no `cmd/` binary may link it) and Markdown guide sections
   (`docs-site/guides/{uz,en}/`), converted by a built-in converter for a documented subset with
   escape-by-default (only http/https/mailto/#anchor links; malicious-input tests); writes one
   self-contained `docs-site/integration.html` (Uzbek default, English switch, palette B, search,
   light/dark, copy buttons, "Try it" variables in sessionStorage with a DEV-ONLY warning,
   endpoint anchors, responsive, accessible). CI fails when the committed file differs.
3. `/docs` on the main and the Kinescope-compatible API host: the same file with a CSP that
   allows only the SHA-256 of its one `<style>` and one `<script>` (no `unsafe-inline`).
4. Safety: placeholders only; a test rejects internal hosts/ports/paths/deploy details; CI
   gitleaks scans `docs-site/`.
5. Verification: CI job starts the dev stack, extracts every curl example from the page (run
   order, captured values and expected status are data attributes written by the generator), runs
   them with test values and checks each status. Screenshots (desktop/mobile × light/dark) in
   `docs/admin-screenshots/docs-html/`. ADR 0014.

### What was built
- `docs/api/openapi.yaml` (22 native operations) + `TestNativeContract` (every response of every
  operation validated with the Phase 14 harness, coverage check).
- `internal/docsmd` — escape-by-default Markdown subset (malicious-input tests).
- `internal/docsgen` + `tools/gendocs` (`make docs-html`, `make docs-check`) — builds
  `docs-site/integration.html` from both specs, `docs-site/examples.yaml` (69 operation examples
  + 8 snippets, every one runnable) and the guides in `docs-site/guides/{uz,en}/` (quick start,
  authentication, uploads, playback incl. IFrame API and token-less trade-offs, audio and
  subtitles, webhooks with HMAC in curl/openssl, Go, Python, Node, PHP, Basic auth and retries,
  migration from Kinescope with the differences table and the importer dry run, errors, limits,
  pagination, sorting, status diagram, FAQ, changelog). Safety gate before writing.
- `docs-site` — the embedded page at `/docs` on the main and the compatible API host, hash CSP.
- `tools/docsrun` + `make docs-e2e` — runs every example against a stack.
- CI: `gendocs -check` (test job), gitleaks also on `docs-site/`, `docs-e2e` job (compose dev
  stack; image push waits for it).
- `e2e/docs_shots.py` — browser checks + screenshots. ADR 0014.

### Found and fixed while verifying
- The api image did not build: `deploy/Dockerfile` did not copy `docs-site/` (found by the
  compose run of docs-e2e).
- page.js stopped for every returning English reader (`filterNav` before the search box variable
  was set) — found by the browser checks.
- Mobile: the grid column `1fr` let long code lines widen the page; the first horizontal-scroll
  check compared against `innerWidth`, which mobile emulation widens, so it passed — now it
  compares against the device width and failed on the old CSS before the fix.
- gitleaks full-history scan flagged the Phase 14 fake key `msk_0123456789ab_x` in a test →
  reviewed allowlist entry (`.gitleaks.toml`).

### Phase 15 — Done when (verified 2026-12-02)
| Criterion | Evidence |
|---|---|
| Generator output equals the committed file (CI) | `go run ./tools/gendocs -check` in the test job; deterministic (`TestBuildDeterministicAndSafe`) |
| CI starts the dev stack and runs every curl example; each returns the documented status | `docs-e2e` job / `make docs-e2e`; local run on the compose stack (separate project, nginx, compat hosts 127.0.0.2–4): 77/77 — `docs/admin-screenshots/docs-html/docs-e2e.out` |
| Native API contract tests pass | `TestNativeContract`: 22/22 operations, coverage check |
| Markdown converter malicious-input tests pass | `internal/docsmd` `TestMaliciousInput` (script, javascript:/data:/vbscript: links, raw HTML, attribute injection) |
| gitleaks clean | gitleaks v8.30.1: `dir docs-site` no leaks; full history no leaks (after the allowlist above) |
| Screenshots desktop/mobile, light/dark | 14 in `docs/admin-screenshots/docs-html/` (+ uz/en); `checks.json` 35/35 |
| Decisions in an ADR | `docs/adr/0014-customer-documentation-page.md` (D3 of ADR 0013 widened to test and build tools) |

Also: `go test -race -p 1 ./...` with Postgres all packages ok; `make lint` 0 issues; actionlint
and the action-pin check pass. Not verified: the CI jobs on GitHub itself (owner item 2).

## Fix — HTTP 409 in the middle of large uploads (branch `fix/tus-offset-409`, 2026-12-09)

Reported: large uploads from the admin panel fail with `409` around the middle. ADR 0015 has
the full decision record.

### Root cause
1. **tusd had no locker.** A PATCH whose browser connection broke kept running on the server
   (every hop of the production chain streams request bodies, so bytes still in flight arrived
   after the browser gave up) and kept appending. Meanwhile Chrome and Firefox **re-send the
   failed request on their own** with the old `Upload-Offset`, and tus-js-client/WebKit ask
   `HEAD` and PATCH from an offset the stale request moves on right after → `409`, or both
   requests append to the same file. Reproduced on `main` with `e2e/run_tus_offset.sh`
   (`API_REF=main`, Chrome, 300 MB, two cuts): 22 × `PATCH 409`, the queue showed "done", and
   **the stored file differed from the source** (silent corruption).
2. `deploy/stack.yml` ran **2 api replicas** (`start-first`): an in-process lock does not span
   replicas.
3. Contributing: 8 MiB chunks hard-coded, six quick client retries (~40 s), no retry on 429.

### Fix
- Server: `internal/tusstore` — file store + shared in-memory tusd locker (HEAD/PATCH make the
  stale PATCH stop and save what it got); `ResumeStalePatch` continues a re-sent PATCH that is
  behind the stored offset (drops the bytes already stored) instead of 409; metric
  `media_tus_stale_patch_resumed_total`. Both tus endpoints (`/v1/uploads`, compat uploader).
- Single api process on local upload storage: Postgres advisory lock (`internal/instancelock`),
  waits 30 s for an old container, otherwise refuses to start; `stack.yml` `replicas: 1`,
  `stop-first`; documented in `docs/deploy.md`.
- nginx: dedicated `location /v1/uploads` (buffering off, HTTP/1.1, body size unlimited,
  `client_body_timeout 120s`, 1 h proxy timeouts); `deploy/nginx/edge-proxy.conf.example` for
  the TLS proxy in front.
- Admin client: `web/admin/static/tus-safe.js` — chunk size from `UPLOAD_CHUNK_MB` (default
  32, 5..256), retry on network/409/423/429/5xx from the server's offset (HEAD), exponential
  backoff with jitter (15 tries), one PATCH in flight per upload across tabs (Web Locks,
  localStorage lease fallback); used by the upload queue (videos + audio sidecars) and the
  tracks tab.
- Contract: a PATCH behind the stored offset now answers 204 (continued) instead of 409; 409
  stays for an offset ahead of the stored one. `docs/api/openapi.yaml`,
  `docs/kinescope-compat/kinescope-compat.yaml` and `contract.md` say so; `TestNativeContract`
  and `TestContractUploaderHost` check both cases.
- Customer guide (uploads): chunking/retry advice; `docs-site/integration.html` regenerated.

### Verification
| Check | Result |
|---|---|
| Go: `internal/tusstore` `TestBrokenPatchOffsetMismatch` (stale PATCH + HEAD retry / browser re-send) | old composer: 409 / corrupted (2 cases fail as expected); new: byte-identical, no 409; `-race -count=5` ok |
| Go: `internal/instancelock` (second replica refused, replacement waits, lost lock reported) | ok (throwaway Postgres) |
| E2E before the fix (`API_REF=main`, Chrome, 300 MB) | 22 × 409, stored file **not** identical |
| E2E after the fix, 2 GB + 5 GB, two cuts per file, Chrome / Firefox / WebKit | all done, 0 × 409, stored files byte-identical (sha256); Chrome/Firefox re-sent the cut chunk and the server continued from the stored offset, WebKit asked HEAD and continued exactly from the stored offset |
| E2E throttled (100 Mbit/s), 300 MB, three browsers | all done in ~23 s, 0 × 409, byte-identical (same two paths as above) |
| `make lint`, `go test ./...` with Postgres | 0 issues, all ok |

Not done here: the TLS proxy on the VPS in front of production still has 300 s proxy timeouts
and the default `client_body_timeout`; `deploy/nginx/edge-proxy.conf.example` is the block to
apply there (owner's server).

## Phase 16 — Persistent upload manager + Finder-style browser (branch `feat/upload-manager-finder`)

Plan approved 2026-12-12 with these owner conditions:
- `ui_prefs` (jsonb): allowlisted schema only — `view` (`list`|`grid`|`columns`|`gallery`),
  `expanded_folders` (folder UUIDs, max 500), sort column/direction, density, grid size —
  validated on the server, max 16 KB, unknown keys rejected; raw `ui_prefs` is never rendered
  into HTML.
- Upload tokens: all of a user's active upload tokens are revoked immediately on logout,
  account disable, role downgrade to viewer, or tenant removal; in-flight tus requests then fail
  with a clear message in the widget. Tests.
- Session keepalive during uploads: the idle timeout is extended only while bytes actually
  progress (paused/stalled uploads do not keep the session alive); the 12 h absolute limit never
  changes. Tests.
- 200-item paging.

### What was built
- **Navigation without page loads** — `hx-boost` on the signed-in layout (links and GET forms),
  `HX-Location` redirects after POSTs, title/sidebar/focus/scroll restored per history entry,
  `historyCacheSize: 0` (no DOM snapshots with signed URLs in localStorage). All page scripts
  are delegated or run from `htmx.onLoad`; the CSP is unchanged.
- **Upload manager** (`web/admin/static/uploader.js`, `upload_widget.html`) — one queue per
  user in localStorage, a floating widget kept across pages with `hx-preserve` (collapsed
  "3/21 · 42%", expanded with per-file progress, speed, ETA, pause/resume, retry, cancel, "open
  folder", minimized), tab title progress, `beforeunload` warning, logout confirmation. After a
  reload: "N ta yuklash uzildi — …", re-choosing the files resumes each item from the server's
  tus offset (`POST /admin/upload/token` for a fresh token).
- **Upload tokens bound to the session** (commit `dc2b88f`): revoked on logout, disable,
  downgrade to a role without upload, tenant removal and 2FA reset; in-flight PATCH bodies are
  cut at once; the widget halts with a sign-in link. `POST /admin/session/keepalive` extends the
  idle timeout only while bytes moved in the last 2 minutes; the 12 h absolute limit is fixed.
- **ui_prefs** (commit `29b129c`): allowlisted schema, validated on the server, ≤ 16 KB,
  unknown keys rejected, never rendered raw.
- **Finder list** on the Videos page (`internal/admin/finder.go`, `queries/finder.sql`,
  `videos.html`, `finder.js`) — ARIA treegrid with folders first, inline expand (remembered),
  sortable columns (name, duration, size, status, languages, modified), 200-item pages loaded on
  scroll, list/grid toggle (remembered), selection (click/Shift/Ctrl/Cmd/Ctrl+A), full keyboard
  model, context and "…" menu, quick look dialog with the player, rename/move/delete dialogs,
  copy embed link, upload here, drag-and-drop moves and OS file drops. Bulk JSON endpoints
  `POST /admin/items/move` and `/admin/items/delete` check every item (scope, tenant, cycles)
  before changing anything; everything is audited.
- E2E: `e2e/run_admin_stack.sh` (isolated stack, optional per-tenant `SEED_SQL`, bandwidth
  limit), `e2e/upload_manager_e2e.py`, `e2e/finder_e2e.py` + `e2e/finder_seed.sql` (5,000
  videos), `e2e/folder_upload_e2e.py` adapted to the Finder. ADR 0016.

### Found and fixed while verifying
- The Finder's `htmx.onLoad` scanned every row for every inserted row (O(n²)): up to 500 ms
  frames while pages loaded; now O(1) per row (≤ 100 ms).
- WebKit scrolled the 5,000-row list at ~58 ms per frame: `content-visibility: auto` and
  `user-select: none` on rows cost on every frame there, and so did a `<table>`; rows are now
  CSS-grid `div`s without either (≈ 29 ms; Chrome/Firefox 16.7 ms).
- htmx's settle step copied `style` attributes with `setAttribute`, which the CSP refuses
  (console errors on every boosted navigation): `style` removed from `attributesToSettle`.
- Re-choosing files after a reload attached a file to only one waiting item when the same file
  was queued for two folders, and a normal add could resume another folder's item: matching
  now resumes every waiting item from the widget, only the same destination otherwise.
- A reload while `POST /admin/upload/create` was in flight left an orphan video and, on resume,
  a "duplicate" prompt for the item's own video: the item now remembers `createPending` and
  asks the server to adopt that video (`adopt=1`; same admin, folder, title and size, upload
  never started; `TestUploadAdopt`).
- Upload progress was stored only on state changes, so after a reload a file could show an old
  percentage (Firefox, where one file often uploads alone): progress is now stored at most once
  a second.
- Found while building Phase 17: leaving a page with a player through a boosted link froze the
  tab. The embed player's watermark guard (a MutationObserver that re-attaches the watermark)
  kept re-attaching it inside the player once the player was no longer in the page — an endless
  loop. The guard and the player's timers now stop when the player leaves the page.
- Enter in the rename dialog cancelled it (Cancel is the default button); the role matrix's
  rename case hit a video deleted earlier in the matrix; the grid's folder icon was stretched.

### Phase 16 — Done when (verified 2026-12-12)
| Criterion | Evidence |
|---|---|
| A 20-video nested folder upload continues across ≥ 5 admin pages and back/forward in Chrome, Firefox and WebKit | `e2e/upload_manager_e2e.py` (21 videos + 6 non-video files, 8 Mbit/s link): 5 boosted pages + back/back/forward, no page load, uploads progress meanwhile, all done — 14/14 checks in each browser (`docs/admin-screenshots/v2/phase16/upload-manager-e2e.out`) |
| A reload offers to resume and continues from the server offset | same suite: "N ta yuklash uzildi" shown, the files re-chosen, the first PATCH after the reload carries `Upload-Offset` > 0 (Chrome 1,310,720, Firefox 6,568,957, WebKit 319,488 bytes), nothing re-uploaded from zero, all finished; `folder_upload_e2e.py` 15/15 in each browser |
| Upload tokens revoked on logout/disable/downgrade/tenant removal; clear message | `TestUploadTokenRevocation`, `TestUploadRevokeInFlight`, `TestUploadTokenEndpointScope`; e2e: signing out in another tab halts the widget with "Yuklash ruxsati bekor qilindi …" and a sign-in link, the queue is kept |
| Keepalive only while bytes move; 12 h absolute limit unchanged | `TestSessionKeepalive` |
| ui_prefs allowlist, ≤ 16 KB, unknown keys rejected, never rendered raw | `TestUIPrefsEndpoint`, `prefs_test.go` |
| The Finder works mouse-only and keyboard-only | `e2e/finder_e2e.py`: mouse (expand/collapse, Ctrl/Shift selection, menu, move, rename, drag-and-drop, delete, sort, grid, OS file drop) and keyboard (Tab, Home, arrows, Right/Left, Shift+Arrow, Space quick look, F2, Delete, Enter) — Chrome 40/40, Firefox 40/40, WebKit 39/39 (`finder-e2e.out`). Correction (Phase 17): WebKit skipped the OS file drop check on a wrong assumption; the drop really lost the file in WebKit (`entry.file()` rejects there), fixed in Phase 17 — now 40/40 in all three |
| Drag-move respects roles | viewer: no draggable rows, no edit actions, Delete does nothing, a forged move is 403 (e2e); `TestFinderMove`, `TestFinderDeleteRename` (scope, cross-tenant 404, cycles 409, all-or-nothing) |
| 5,000 items scroll smoothly | 5,000-video folder (`finder_seed.sql`): steady scroll p95 16.7 ms (Chrome), 17.1 ms (Firefox), 31 ms (WebKit, software rendering); loading all 25 pages while scrolling max frame 67 / 67 / 113 ms; select all 5,000 in 0.35 s |
| Role, CSRF and cross-tenant tests extended | `TestRoleMatrix` and `TestIDORCrossTenant` with the new routes, `TestCSRFOnEveryStateChangingRoute` (walks every POST route), `TestFinderList`, `TestUploadAdopt` |
| Screenshots desktop/mobile, light/dark | `docs/admin-screenshots/v2/phase16/` (Finder and upload widget, three browsers); `v2/e2e/` retaken |
| ADR | `docs/adr/0016-upload-manager-and-finder.md` |

Also: `make test` (Postgres) and `make lint` pass. Not verified: real Safari on macOS/iOS
(Playwright WebKit on Linux only) and a production-size network.

## Phase 17 — Multiple views + visual refresh (branch `feat/views-refresh`)

Owner decisions after the build (2026-12-12): the cards' resting shadow, removed for Firefox's
scrolling, is accepted; the seek-bar frames go to a future phase; the nginx template change
(sprite files) is deployed by the owner together with Phase 18.

Design gate: Grid and Gallery in the refreshed style (`docs/admin-screenshots/v3-preview/`),
approved by the owner 2026-12-12 with these decisions: view shortcuts are plain 1–4 while the
list/grid has focus (never in inputs, selects, textareas, contenteditable or with modifiers) and
are shown in the toolbar tooltips; the glass top bar's scroll cost is measured in WebKit and its
blur is dropped if it is not smooth, with the numbers in the ADR.

### What was built
- **Four views** on the Videos page — List (Phase 16), Grid, Columns, Gallery — with the same
  selection, keyboard, context menu, rename/move/delete, drag-and-drop, OS file drops and role
  checks. **Columns**: each folder level opens in a new column to the right, a video opens a
  preview (poster, details, quick actions); arrows move within and across columns; the path is
  kept per tab and restored after a reload. No new endpoints: columns use the Phase 16 rows and
  quick-look endpoints (`level=1`, `panel=column`).
- **Shortcuts 1–4** (list, grid, columns, gallery), in the tooltips and the keyboard hint line;
  focus stays on the same item.
- **Density** toggle (compact/comfortable) for the list and the columns, remembered in `ui_prefs`.
- **Hover-preview frames**: worker job `sprites` (key frames of the smallest rendition, up to 100
  tiles of 160×90 in one JPEG + WebVTT index, `videos/<id>/sprites/<version>/`), enqueued when a
  video becomes fully ready or a replacement is switched in; `mediactl sprites backfill`
  (`--tenant`, `--batch`, `--dry-run`, safe to re-run); migration 00014
  (`sprite_version`, `sprite_count`); the frames follow the pointer over a card in the grid and
  the gallery strip. nginx: the `/hls/` allowlist gains the two sprite files (template change;
  **not deployed** — needs the owner's approval for the VPS).
- **Visual refresh**: glass only on floating layers (menus, dialogs, the upload widget); the top
  bar is solid on its own compositing layer (measured, ADR 0017); contrast fixes found by the
  new automatic check (the "ready" chip in light, the selected column row in dark).
- ADR 0017.

### Found and fixed while verifying
- **The Phase 16 WebKit "39/39" was a real bug.** The skipped check was the OS file drop: WebKit
  rejects `FileSystemFileEntry.file()` with `NotFoundError` for dropped files and our code
  swallowed the error, so the drop did nothing. Top-level files now come from `getAsFile()`;
  the check runs in WebKit too (Finder 40/40 in all three browsers).
- Scrolling 5,000 grid cards under a resting pointer: hover effects on every card passing under
  it (WebKit p50 151 ms) → a scroll shield over the results while scrolling; its idle timer could
  lock WebKit in a ~300 ms-per-frame loop → the idle check runs in a frame (ADR 0017 §6).
- Firefox grid p95 33 ms: SVG icons faded with `opacity`, and the cards' resting shadow (ADR 0017 §6).
- Columns: a pending column-open timer re-opened a column after Left; the gallery timer could
  target a swapped-out stage (`htmx:targetError`).

### Phase 17 — Done when
| Criterion | Evidence |
|---|---|
| All four views work with mouse and keyboard in Chrome, Firefox and WebKit | `e2e/views_e2e.py` (5,000-video seed): 1–4 shortcuts (tooltips, focus kept, ignored in inputs and with modifiers), columns by mouse (open folder/video, path kept, empty folder, path restored after reload, context menu, drag between columns, OS file drop into a column) and by keyboard (Right/Down/Left/End/Space/Escape/Enter), density, viewer (nothing draggable, no edit actions), 5,000 items — **35/35 in Chrome, Firefox and WebKit**; `e2e/finder_e2e.py` (list, grid, Phase 16 behaviour) **40/40 in all three**; upload manager 14/14 and folder upload 15/15 in all three |
| Hover-preview frames for new and backfilled videos | `TestSprites` (job after transcoding; sheet size and VTT cues; backfill selects only videos without current frames, then none; a stale-version job does nothing; a replacement makes the video eligible again), `TestSpritePlan/VTT/Segments/Sheet`; e2e: the frame follows the pointer and the sheet loads, in all three browsers (`v3_preview_shots.py`) |
| Contrast checks pass in both themes | `v3_preview_shots.py` measures the rendered text over its composited background (4.5:1, 3:1 large) in grid, gallery, columns and compact list, desktop and phone, light and dark — all pass in Chrome, Firefox, WebKit |
| New endpoints covered by role / CSRF / cross-tenant tests | no new routes (columns reuse rows/quick look); `TestFinderColumnsAndSprites` (column rows and preview: cross-tenant 404; sprite URL only for the current version), `TestRoleMatrix`, `TestCSRFOnEveryStateChangingRoute`, `TestIDORCrossTenant` pass |
| 5,000 items smooth in every view | Steady scroll with the pointer resting over the items, p50/p95: grid Chrome 16.7/16.8 ms, Firefox 17.1/17.1 ms, WebKit 36/44 ms (software painting; Phase 16 list there 31/36 ms); a column with 5,000 items 16.7/16.8, 17.1/17.1, 16/17 ms; the list as in Phase 16 (16.7 / 17.1 / 31 ms). Not measured separately: the gallery's horizontal strip with 5,000 items (same cards and paging). Top bar and glass measured in `e2e/scroll_perf.py` (ADR 0017 §5) |
| Screenshots updated | `docs/admin-screenshots/v3/` |
| ADR | `docs/adr/0017-views-sprites-and-visual-refresh.md` |
| Seek-bar frames in the player | **moved to a future phase** by the owner (2026-12-12): the embed uses the browser's native controls, and a custom control bar would change the public embed for every tenant; `thumbs.vtt` is produced for it (ROADMAP, "Kelajakdagi bosqichlar") |

## Phase 18 — HLS link hardening (branch `feat/hls-link-hardening`)

Plan approved 2026-12-12. Owner decisions on the plan:
- The pilot (MyRobo) plays through the Kinescope-compatible player page, so the origin lock and the
  short links cover that page too (it uses the same `player.js`, and `/hls/` on its own host).
  Links in compat API responses (stable and signed `hls_link`, posters) stay unlocked.
- Posters and preview frames: `Sec-Fetch-Dest: image` is allowed for same-origin `.jpg` files.
- The API's `hls_url` keeps its `ttl_seconds` lifetime (players we do not control cannot refresh);
  10-minute links with refresh are for pages that run our player (embed, compat player, admin).
- Admin links follow the tenant's lock; admin previews refresh too; the admin "HLS test link"
  becomes an app link while the lock is on.
- Native Safari (iOS 17.0 and older; iOS 17.1+ plays through hls.js): option A — 10-minute links,
  the player reloads the source at the current position before expiry. Option B (a link for the
  whole video) rejected: the server cannot tell a native player from a script.

Additions (owner, 2026-12-12):
1. App links ("a") are issued only through an API key (`POST /v1/videos/{id}/playback-token`,
   `kind: "app"`). The embed, compat and admin refresh endpoints never return one, not even for
   the native Safari fallback (tested). Only exception: the admin "HLS test link" (VPN + session),
   audited.
2. Every refresh endpoint is rate-limited per IP and per video (above all the compat token-less
   page); the signed page token is bound to one video and short-lived.
3. ADR 0018 notes that MD5 comes from nginx `secure_link_md5` and is accepted, and requires a
   secret of at least 32 random bytes; the deploy doc gets the secret rotation procedure.
4. With the lock on, when playback still gets 403 after one refresh retry, the player shows a clear
   message and sends one client log event (no tokens), so iPhone failures reach the logs before
   customers report them.

Unchanged: no change on the MyRobo VPS; one combined nginx diff (Phase 17 sprites + this phase)
with apply and rollback commands at the end; deploy nginx then API, roll back API then nginx; the
lock is off by default.

### What was built
- **Link modes in the signature** (nginx): open links keep the old format; locked (`/l/`) and app
  (`/a/`) links sign the mode too, so it cannot be changed or dropped. Locked links are served only
  to our player on its own origin (`Sec-Fetch-Site: same-origin` with `Sec-Fetch-Dest` empty,
  video, audio or track; image for `.jpg` posters and preview frames); app links also to clients
  that send no Fetch Metadata. Everything else is 403 with the CORS headers kept; `Vary` on both
  headers. The `hls_json` line gains the mode, the signature state, both headers and, for lock
  refusals only, the User-Agent.
- **Link secret**: at least 32 random bytes (64 hex, or 43+ characters in another encoding; no
  quotes, `$`, `\` or white space), enforced by the API config and the nginx entrypoint.
- **Tokens kept out of the logs**: the base image's second `combined` access log, the error log of
  missing files under valid links, and malformed `/hls/` requests no longer print link or embed
  tokens.
- **Tenant setting** `hls_origin_lock` (migration 00015, default off): platform admins only (tenant
  page card "HLS link protection", `POST /admin/tenants/{id}/hls-lock`) and
  `mediactl tenant set-hls-lock`; audited with the value before and after.
- **Who gets which link** (ADR 0018 §4): pages that run our player (embed, compat player, admin
  previews, posters, preview frames) get locked links when the lock is on and never app links;
  `POST /v1/videos/{id}/playback-token` takes `kind: "web"|"app"` (app → app link with the lock on);
  the admin "HLS test link" becomes an app link with the lock on, audited with `link_mode`; the
  compat API's links (signed and stable `hls_link`, poster redirects) stay open.
- **Short links with refresh** for the player pages: `HLS_LINK_TTL` (10 min, 30 s–1 h), never
  longer than the page's credential. `POST /embed/{id}/refresh` (embed token),
  `POST /embed/{video_id}/refresh` on the compat host (embed token, or the token-less page's signed
  page token `mpv`: one video, renewed with each refresh, ends `PLAYBACK_TOKEN_TTL` after the first
  load; the token-less switch and the privacy are checked again each time),
  `POST /admin/videos/{id}/hls-link` (view permission, scope, CSRF). Limited per client IP and per
  video across all hosts; `hls_link_refresh_total{endpoint,result}`.
- **Player** (`web/embed/player.js`): hls.js requests always use the current link and renew it
  shortly before expiry (only while loading: a paused player does not refresh); one 403 is retried
  with a fresh link. Native HLS swaps the source for a fresh link at the current position before
  expiry while playing, renews on play when due, and gets one renewal after a media error. A
  failure that remains shows a message in uz/ru/en, stops renewing, and sends one event to
  `POST /embed/{id}/event` (never the link; one API log line with the User-Agent and the lock,
  no tokens; `player_events_total{event,engine,origin_lock}`).
- **Found on the way**: the admin tenant page always showed the three compatibility switches as off,
  so saving the form switched off any the admin did not tick again (fixed, 57611bf).
- **e2e**: `e2e/run_lock_stack.sh` (isolated stack: its own Postgres, the API, the real nginx image
  with TLS, the worker; `HLS_LINK_TTL=30s`) and `e2e/hls_lock_e2e.py`.
- **Docs**: ADR 0018; customer guide (en, uz) "Link protection" with the `kind: "app"` example;
  `docs/deploy.md` (order, secret check, settings, what to watch, edge proxy, secret rotation);
  `deploy/stack.yml` takes the secret's name from `SECURE_LINK_SECRET_NAME` for rotation.

### Found and fixed while verifying
- The first browser run passed "opened directly" and "another origin" for the wrong reason: the
  link it used had expired (nginx logged `"link":"expired"`). The checks now take a link minted a
  moment before, require a same-origin request with that link to get 200, and check after the last
  request that the link was still valid; every 403 in the nginx log is `"link":"ok"`, i.e. the lock.
- hls.js loaded the whole 150 s test clip at once — its buffer goal grows to `maxBufferSize`
  (60 MB) ÷ bitrate, up to 600 s for a 360p rendition — so no refresh ever happened. The pages the
  e2e plays get an 8-second forward buffer (a wrapper around `window.Hls` in the test only), so the
  player keeps loading as it does in a lesson longer than its buffer.
- `TestPlaybackLinkModes` expected the embed page's link to live as long as the embed token; it now
  checks the short link (`playlinktest.Check`).
- Native path: after a failure was on screen, the renewal timer kept renewing the link and swapping
  in a source that would be refused again, every ~8 minutes. A shown failure now stops renewals
  (found while writing the refused-playback e2e, which covers it).
- The first CI run of PR #3 on GitHub (2026-12-13) failed in govulncheck. Six Go standard-library
  advisories published after `main`'s last run (GO-2026-7037, -7038, -7039, -7049, -7051, -7052:
  net/http and its HTTP/2 code, mime/multipart, encoding/json) are all reachable from our code and
  fixed in Go 1.27.5. `go.mod` and the build image (`deploy/Dockerfile`) moved to Go 1.27.5;
  govulncheck is clean, and `make test` and `make lint` pass.

### Phase 18 — Done when (verified 2026-12-12)
| Criterion | Evidence |
|---|---|
| Go/nginx tests with curl for every header combination, lock on and off | `deploy/nginx/nginx_test.go` on the real image (`make test-nginx`, CI job "nginx"): every mode × `Sec-Fetch-Site` × `Sec-Fetch-Dest` × file kind, absent headers, tampered and removed modes, expiry, bad tokens, CORS and `Vary` on 200 and 403, no token or secret in either log stream. Go: `TestPlaybackLinkModes`, `TestEmbedRefresh`, `TestEmbedPageLink`, `TestRefreshRateLimits`, `TestEmbedEvent`, `TestCompatRefresh`, `TestCompatPageLinks`, `TestCompatRefreshLimits`, `TestCompatEvent`, `TestPreviewLink`, the role, CSRF and cross-tenant matrices; `make test` (throwaway Postgres) all ok, `make lint` 0 issues |
| Playback past two refreshes in Chrome, Firefox and WebKit | `e2e/hls_lock_e2e.py` on `e2e/run_lock_stack.sh` (real nginx with TLS, 30-second links), lock on: the embed page renews twice and plays on (t ≈ 48 s, 36 requests all 200 over 3 locked links, no message, no event) and the token-less compat page renews with its page token — in all three |
| A link opened directly gets 403 (lock on) | a link minted a moment before: fetched by its page 200; `master.m3u8` and `poster.jpg` opened in a tab 403 while it is still valid; nginx logs those 403s as `"link":"ok"` (the lock, not expiry) — all three |
| Another origin's hls.js gets 403 (lock on) | the same link from `http://127.0.0.1:<port>`: hls.js 403, `fetch()` 403 — all three |
| Native HLS path | Chrome plays HLS itself with hls.js blocked: two source swaps at the current position, t ≈ 44 s, 79 range requests (`same-origin`/`video`) over 3 locked links. Firefox and Playwright's WebKit build do not play HLS natively (skipped there); iOS is an owner item |
| A refusal that remains: message and one event | every `/hls/` request answered 403: the player renews once, retries, shows "This video could not be played in this browser…" and sends exactly one `playback_refused` event (204), never the link — hls.js in all three, native in Chrome; the api logged exactly one `player event` line per report, without links or tokens (checked by the runner) |
| App links only through API keys | `playlinktest.Check` rejects any `/a/` link from the embed, compat and admin refresh endpoints and pages, also for requests with iOS native headers (`AppleCoreMedia`, no Fetch Metadata); in the e2e every link of the player pages is locked or open |
| Rate limits on every refresh endpoint | `TestRefreshRateLimits`, `TestCompatRefreshLimits`: per IP and per video, shared across the hosts, `Retry-After`; the compat page token is bound to one video and ends with the page (`TestCompatPageLinks`, `TestCompatRefresh`) |
| Lock off: everything plays as before | the embed and token-less compat pages renew and play with open links, a fresh link plays in a tab and on another origin (200) — all three; `e2e/player_e2e.py` (desktop Chrome, Firefox, WebKit, Pixel 7, iPhone 15) passes on the same stack. Its QoE shows two non-fatal `fragLoadTimeOut` per profile: the test sleeps 13 s inside Playwright's sync API, which holds the requests it proxies (the test's own, unchanged since Phase 8) |
| Customer docs and ADR | `docs-site/guides/{en,uz}/05-playback.md` "Link protection" (who needs `kind: "app"`, what the lock refuses, not DRM), `native.playbackTokenApp` example; `make docs-check` ok; `docs/adr/0018-hls-link-hardening.md` |
| nginx diff and commands for the owner | in the phase report: one combined diff against `main` (Phase 17 preview frames + this phase), apply nginx → API, roll back API → nginx, the lock stays off |

Owner items:
1. **Real iPhones before turning the lock on** for any tenant: iOS 17.1+ (hls.js with
   ManagedMediaSource) and iOS 17.0 or older (native HLS). With the lock on for a test tenant,
   watch nginx `hls_json` lines with `"status":403,"link":"ok"` (with `ua`) and the api's
   `player event` lines; turn it off with `mediactl tenant set-hls-lock --id <tenant> --off`.
2. **Production link secret** must be at least 32 random bytes before the new nginx and API start
   (`docs/deploy.md`, "HLS link hardening"); otherwise rotate it first.
3. **The TLS proxy / tunnel in front of nginx** must pass `Sec-Fetch-Site` and `Sec-Fetch-Dest`:
   after the deploy (lock still off) the `hls_json` lines of browser requests show non-empty
   `fetch_site` and `fetch_dest`.

## Phase 19 — Admin UI in the "Oqim" design (branch `feat/oqim-admin-ui`)

Plan approved 2026-12-13, including its decisions:
- no top bar on desktop: language and theme move to Account (the language links stay on the
  signed-out pages);
- logout at the bottom of the sidebar;
- the dark theme is derived from the light tokens (there is no mockup for it);
- no blur on the upload widget or the context menus;
- status chips without counts;
- the wordmark in lowercase, by CSS;
- the login footer line "Maʼlumotlar Oʻzbekistonda saqlanadi" is dropped (it depends on the
  deployment);
- the old sidebar cookie `admin_sb` is still read for one release.

Owner changes to the plan (2026-12-13):
1. Fonts: U+02BB (ʻ, in oʻ/gʻ) and U+02BC (ʼ) must be in the Inter and Space Grotesk subsets; a
   test renders "Oʻzbekiston, gʻalaba" without a fallback font.
2. The TOTP issuer does not follow `BRAND_NAME` (the name is not trademark-checked yet):
   `TOTP_ISSUER`, default `media-service` (the current issuer).
3. Logo responses, above all SVG: `Content-Security-Policy: default-src 'none'; style-src
   'unsafe-inline'; sandbox` and `nosniff`, so an SVG opened directly cannot run script on the
   admin origin; tested.
4. The new JS silently ignores a 400 for `sidebar_collapsed` (after a rollback, the previous
   server rejects the unknown key); tested.

The mockups need the design canvas runtime (`support.js`), which is not available, so they are
compared against their HTML source; the owner compares `docs/admin-screenshots/v4/` with the
canvas. If `design/oqim/png/` appears later, it is used.

### Plan
One commit each: the mockups (`design/oqim/`); this entry; fonts; brand config, logo and TOTP
issuer; tokens and base components; the shell (sidebar, `ui_prefs.sidebar_collapsed`, drawer, no
desktop top bar); login, code and invite pages; videos; the video page; upload and the widget;
users, API keys, webhooks, audit, account, tenants and error pages; the overview; e2e, screenshots
and frame times; ADR 0019 and the evidence. No migration and no required env change.

### Not built: in the mockups, not in the backend
In ROADMAP (19-bosqich, "Keyinga qoldirilgan ishlar"). Showing what an existing query already
returns is in scope; anything that needs new SQL, a new parameter, a new endpoint or new data is
on this list. Priority set by the owner:
1. The failure reason on cards and rows (it is on the video page and the overview).
2. The transcode percentage, on the videos and in the overview queue.
3. The audit tenant filter and column (the SQL takes `tenant_id`; the handler does not pass it).
4. Invite e-mails ("Needs Jaloliddin" #14).

Then, unordered: the sidebar disk card; on the overview, the 14-day views chart, 30-day watch
hours, average start time, "+N this week", webhook deliveries in the activity feed and the upload
percentage in the queue; per-folder status counts and the total folder size; the video
"Statistika" tab and the subtitle source encoding label; tenant admins editing their allowed
domains; for webhooks, the latest deliveries of every endpoint on the list page (now on each
endpoint's page), the 24-hour success rate, response time, the video title in deliveries and
Kinescope-format endpoints with Basic auth; audit free-text search and CSV export; editing your own
name, one-step 2FA device replacement and a sessions list with browser/OS names.

### What was built
- **Mockups as reference**: `design/oqim/` unchanged (17 boards; the canvas runtime was not
  delivered, so they were read as HTML source). Nothing is copied from them: the pages are the
  existing Go templates with new markup and one stylesheet.
- **Fonts**: Inter (variable, 400–600) and Space Grotesk 600 as the unmodified Google Fonts woff2
  subsets with their OFL texts, vendored by `web/admin/vendor_fonts.py` (sha256 per file; fails
  unless every character the UI relies on, U+02BB and U+02BC among them, is in the subset that
  serves it). Latin subsets preloaded (Inter 48,368 B, Space Grotesk 13,284 B); fallback faces
  with the web fonts' metrics, so text does not move when they arrive.
- **Brand from config**: `BRAND_NAME` (default "Oqim"), `BRAND_LOGO_FILE`, `BRAND_ICON_FILE`
  (SVG, PNG or WebP by content, ≤ 256 KB, checked at start) for titles, sidebar, sign-in pages and
  favicon; `/admin/brand/logo|icon` with `Content-Security-Policy: default-src 'none'; style-src
  'unsafe-inline'; sandbox` and `nosniff`. `TOTP_ISSUER` (default `media-service`) does not
  follow the brand.
- **Tokens and components**: light tokens from the mockups, a dark theme derived from them
  (`light-dark()`), AA deviations measured on the page with the real glows (ADR 0019 §4); one
  `body::before` layer with three radial glows; buttons, fields, pills, tables, cards, tabs,
  popovers. No `backdrop-filter` except the sign-in card and modal dialogs (solid fallback).
- **Shell**: sidebar 232 px / 76 px collapsed with a Lucide icon per item, account block and
  logout at the bottom; no desktop top bar (language and theme on Account); phones keep a compact
  bar and the drawer. State in `ui_prefs.sidebar_collapsed`, stored only when true; a 400 for it
  is ignored silently and the state kept in the old `admin_sb` cookie, which the server still
  reads for one release.
- **Sign-in pages** (variant A, LoginGlass): always dark, glass card, language switch below; the
  2FA code is one real input under six boxes (paste, autofill, screen readers, no-JS); new
  `POST /admin/login/cancel` ("Orqaga") ends the password-only session.
- **Pages**: overview (stat cards, status bars, queue and failures, recent audit entries with the
  audit permission), Videos (breadcrumb, search, four views as a segmented control, status chips,
  "Filtrlar" popover; glass cards with a hover-only shadow), the video page (player and details
  side by side, tabs Umumiy · Til va subtitrlar · Embed), upload page and widget, users, API keys,
  webhooks, audit (quick periods), account, tenants, error pages. Lucide icons only: the Fluent
  Emoji 3D set is removed.
- **Behaviour kept**: roles, 2FA, invites, upload manager with `hx-preserve`, the four views,
  density, keys 1–4, hover frames, `ui_prefs`. No migration; no required environment change.
- **Tests**: a Go test renders every page and every Videos view and fails on inline script, event
  handlers or style attributes. New e2e: `oqim_e2e` (fonts, sidebar, phone drawer, sign-in and 2FA
  boxes, keyboard focus, reduced motion, no foreign requests), `brand_e2e`, `oqim_shots.py` with
  `v4_seed.sql` (the v4 screenshots, with AA contrast on every shot); `scroll_perf.py` measures
  the decisions of ADR 0017 and 0019. The isolated stack can run a transcoding worker
  (`WORKER=1`), and the admin, test-link and upload suites moved onto it. `make e2e-admin` runs
  every admin suite in the three browsers (not in CI: about 30 minutes). `make e2e-shots` makes
  the full screenshot set, and the `admin-shots` workflow uploads it as a CI artifact for every
  pull request that changes the admin panel. `e2e/upload_reload_big_e2e.py` (opt-in): a 2 GiB
  upload continues after a reload.
- **Docs**: ADR 0019; `docs/admin-screenshots/v4/`: the index and eight key scenes (the full set
  is the CI artifact); `docs/deploy.md` "Brand".

### Found and fixed while verifying
- WebKit frame times (5,000-card grid p95 79–87 ms, every frame over 50 ms): the glows were on a
  `position: fixed` layer, which Playwright's WebKit repaints in full every scrolled frame. The
  glows now scroll with the page (48c0bf2); a first version cut the bottom glow in a line under
  the first screen, fixed in 16972cb.
- An invisible resting shadow on every card cost Chrome's grid p95 33 ms with the pointer over
  it; the shadow now exists only while a card is hovered (16.7 ms).
- The audit "Older" link put its query after `?` in `href`, which `html/template` escapes as one
  value: it only worked through htmx. Links are whole URLs now (5ad7222).
- The audit date filters started the day in the server's zone (UTC in containers) while every
  time is shown in Asia/Tashkent (8644e82).
- A search on the Videos page showed "Barcha tenantlarning videolari" under the heading for a
  tenant user and for a platform admin filtering one tenant (74d2ab2, with a test).
- The video page's active tab measured 4.47:1 where the violet glow is strongest (4973589).
- The new-tenant form's placeholder and hint and `mediactl tenant create --help` used the pilot
  customer's domain as the example (5b9f4e9).
- `player.js` threw when the Finder's quick look closed before the script arrived (e974309).
- Test races fixed in the tests: Chrome applies `autofocus` at the next rendering update, which
  can come after "load" (the 2FA checks wait for the focus); Playwright's click retry scrolled the
  page during a card's lift and the Finder closed the menu it had just opened; WebKit reported
  the 404 scene's own status while `page.url` was still the previous page; a closed `<details>`
  still lays out its content, so the contrast audit counted closed popovers (it now asks
  `checkVisibility()`).
- The per-IP sign-in limit (10 at once, then one per 90 s) is shared by every e2e browser on
  127.0.0.1; the suites send their own `X-Real-IP`. In production, an office behind one NAT
  address shares it too: a follow-up adds a per-account limit and a higher per-IP one (Phase 19
  review; on `docs/release-follow-ups`).

### Phase 19 review (2026-12-13)
The owner held the merge: root-cause the two failures of the first `make e2e-admin` run instead
of calling them flaky, take the full screenshot set out of the history, write the Uzbek
apostrophes, and record the login-limit follow-up.

1. **Enable 2FA on Account: no success message. A product bug, in every browser.** Headed runs
   (xvfb; Chrome 158, Firefox 159, WebKit 27.2, trace and screenshots) against the `admin.js`
   before d42dd13: after "Yoqish" the code field (`account.html:48`, `autofocus`) got the focus
   from the browser itself 2–14 ms after the swap, and 20–50 ms later htmx settled the page and
   the `htmx:afterSettle` handler moved the focus to `<main>` (`admin.js:200-209` before d42dd13,
   `main.focus()` on line 208). A user who types the code at once, as the autofocus invites,
   typed into `<main>`: the field stayed empty, Enter did nothing, and "Tasdiqlash" only brought
   the browser's own "Please fill out this field" — no request, no message, in all three
   browsers. Clicking into the field first worked in all three. Not involved: the response
   (`start2FA` renders the page itself, no redirect: `auth_handlers.go:292-315`), the message
   (`?msg=ok.2fa_on` comes with the confirm's `HX-Location`, `auth_handlers.go:348`,
   `server.go:424-445`, and the confirm was never sent), the six-box code widget (only on the
   sign-in code page, a full load without hx-boost: `totp.html:15-18`, `layout.html:27`; typed at
   once it worked in all three with the old code too) and `autocomplete=one-time-code`. Why the
   suites failed only in Firefox and WebKit: their step used `fill`, which focuses the field by
   script and then sends the text as a separate `insertText`; when the settle came in between,
   Chromium's `insertText` still put the code into the field and the focus back on it, Firefox's
   and WebKit's went to `<main>` (the headed probe, `insertText` with the focus on `<main>`: the
   field filled in Chrome only). The old steps 100 times per browser: Firefox 22 failures, WebKit 1,
   Chrome 0. Fixed in d42dd13 (`admin.js:206-218`): a focus inside the new page stays; after the
   swap without an autofocus `<main>` still gets it. `admin_e2e` is now that user
   (`admin_e2e.py:99-125`): the code typed with real key events once the page has settled, no
   click into the field, then Enter. Against the old `admin.js` it fails in all three browsers
   (focus on `main`, the field empty, no message); on the fix the suite passed 10 runs in each
   browser (table below).
2. **upload_manager in WebKit: "after the reload every upload started again at offset 0". A test
   bug.** No upload restarted. The step reloaded once the saved queue showed an item uploading with
   0 < progress < size, taken for "the server has acknowledged a chunk"
   (`upload_manager_e2e.py:189-192` before 0cf6cd4). But `progress` is what the browser reports as
   sent (`uploader.js:421`), stored at most once a second (`uploader.js:89`). Measured per PATCH
   (MBPS=4, the Kurs folder, two runs per browser): Chrome and Firefox fire one upload progress
   event per request, once the whole body is handed over, for a 54 KB clip and a 5 MiB chunk
   alike; WebKit fires one per 8 KiB — 7 or 8 for a clip, all in the same millisecond, 593 to 640
   for a chunk. So only in WebKit can the saved queue show a clip "partly sent" (32,768 of 53,790
   bytes in one of the two runs) while its whole body is already out and the server stores it in
   full. When that comes before the 20 MB video has started (in that run three clips were in
   flight and the video was still queued), nothing is partial: after the reload the clips' tokens
   answer 409 and they are done (`uploader.js:315`), and the others start at 0 because the server
   holds nothing of them — "resumed 0, first offsets [0, …]" is the right outcome of that moment.
   Phase 19 did not touch the resume key: the queue in localStorage
   (`admin-upload-queue:v2:<user>`) matches files by tenant, folder, path, size and modification
   time, and the tus URL comes from the video ID (tus-js-client fingerprints stay off); the same
   failure was already in a log of 2026-12-12. Fixed in the test (0cf6cd4): the step reloads once
   the server has confirmed one chunk of the 20 MB video and checks that the video's first PATCH
   after the reload starts at or after that offset. `e2e/upload_reload_small_e2e.py` reproduces
   the failing moment every time: a hook in the page keeps the uploader from hearing the answer
   to each PATCH once its body is out, so the reload comes while the server holds three clips in
   full, unknown to the browser, and a fourth has not started. The old step's numbers come out
   (resumed 0, first offsets [0]) in every run, and what must happen is checked: the three are
   not sent again (their token answers 409), the fourth is uploaded once from 0, nothing restarts
   from zero, all four are done.
3. **10 runs of each suite in each browser**, every run on a fresh isolated stack, from the two
   fixes (before the apostrophe commit), no suspend during any run:

   | Suite (checks per run) | Chrome | Firefox | WebKit |
   |---|---|---|---|
   | `admin` (18 in each browser) | 10 of 10 | 10 of 10 | 10 of 10 |
   | `oqim` (Chrome 72, Firefox and WebKit 63) | 10 of 10 | 10 of 10 | 10 of 10 |
   | `upload_manager` (14 in each browser) | 10 of 10 | 10 of 10 | 10 of 10 |
   | `upload_reload_small` (9 in each browser; after the apostrophe commit) | 10 of 10 | 10 of 10 | 10 of 10 |
   | `admin` with the 2FA step of e285b34, the code typed at once (18 in each browser) | 10 of 10 | 10 of 10 | 10 of 10 |

4. **A large file resumes after a reload** (`e2e/upload_reload_big_e2e.py`, opt-in): a 2 GiB
   file with the production chunk size (32 MiB); the page reloaded once the server had confirmed
   30 % (671,088,640 bytes), the file chosen again in the widget. WebKit went on from 671,498,240
   (the part of the cut chunk that had reached the server), Chrome from 690,208,768, Firefox from
   704,643,072: one HEAD, no PATCH from 0, no second upload, and the stored upload has the
   source's size and SHA-256 — 7 of 7 checks in each browser.
5. **The final `make e2e-admin` run (2026-12-13, 23:47 to 00:11): 8 of 10 suites passed; neither
   failure is in the product.**
   - `finder`, scrolling 5,000 rows: p95 over the limit in all three browsers at once (Chrome
     33.3 ms, Firefox 33.2, WebKit 60, against 16.7, 17.1 and 34 from `scroll_perf.py` on the same
     tree). The suite ran from 23:47 to 23:52, while another project's tests on the same machine
     started 39 Postgres containers, four at a time from 23:47:50 (750 to 870 journal lines a
     minute from 23:47 to 23:49 and 655 at 23:51, under 30 a minute before). The rerun on the
     same tree with the machine otherwise quiet (2026-12-14, no journal line from that project):
     120 of 120, scrolling p95 Chrome 16.7 ms, Firefox 17.1, WebKit 36, with 0, 0 and 2 frames
     over 50 ms (4, 47 and 291 in the failed run).
   - `admin` in WebKit, "no console errors": "…/360p/seg_00000.m4s due to access control checks."
     and the same for `720p/index.m3u8`, on the video page's Tracks tab. A test bug. Traced in the
     page (every XHR, hls.js event and page lifecycle event on one clock): `pages()` left each video
     page the moment it had loaded (`admin_e2e.py:203-206` before the fix), while its player was
     still fetching playlists. WebKit cancels a page's loads as soon as a full navigation starts
     (after `beforeunload`, about 15 ms before `pagehide`), with the page still running; hls.js
     took the cancelled load for a network error and at once made a new request (in the trace, the
     720p playlist after the cancelled 360p one); WebKit refused it in the page being left and
     logged "XMLHttpRequest cannot load … due to access control checks." with the source
     "javascript", which Playwright reports as a pageerror (split at the first colon, hence
     "/localhost:9444/…"). Nobody sees it: the request never leaves the browser, the page is gone
     about 15 ms later, and the panel's own navigation stops the player before the swap
     (`stopPlayer`, `admin.js:159-166`, called on `htmx:beforeSwap`, `:181`). In Chrome the page
     being left logs no hls.js error; in Firefox hls.js records one, and there is no console
     error. Reproduced every time by holding the 360p playlist open while the test leaves (WebKit
     10 of 10; Chrome and Firefox 0 of 5); left once no request is in flight, 0 of 10. Fixed in
     the test (44f53f2): `settle_player` (`admin_e2e.py:76-84`) waits for network idle before the
     test leaves a page with the player (`:191`, `:220`, `:247`); `admin` then passed 10 runs in
     WebKit and 2 in Chrome and Firefox, 18 of 18 checks each, every run on a fresh stack.
   - Found on the way, not fixed (the embed player, outside Phase 19): the embed counts every
     hls.js error in its QoE beacon (`player.js:273-275`) and sends the beacon on `pagehide`
     (`player.js:311`). A viewer who leaves a page in Safari or Firefox while a playlist or segment
     is loading therefore reports one or two non-fatal `networkError`s that playback never had
     (`media_qoe_errors_total`, the dashboard's errors-by-type panel; the alert counts fatal errors
     only). A follow-up keeps the errors of a page being left out of its last beacon; the owner
     agreed (2026-12-14) to do it on its own small branch and PR once Phase 19 is merged and
     stable, as it changes the public player.
6. **Screenshots out of the history.** The branch was rewritten before it was pushed: the commit
   with the 300 shots (41 MB) is gone, and git keeps `v4/README.md` and eight key scenes (Chrome,
   desktop, light, WebP). The full set is the `admin-screenshots-v4` artifact of the
   `admin-shots` workflow, `make e2e-shots` locally (ADR 0019 §10). A fresh clone of the final
   branch, after `git gc --prune=now`: `size-pack` 261.95 MiB, 3,513 objects (the old branch:
   300.99 MiB); a push sends 0.98 MiB for its 43 commits (the old branch: 40.03 MiB for 37).
   The old branch is kept outside the repository as a bundle until the owner lets it go.
   `main` alone, measured the same way: 260.99 MiB, 254 MiB of it PNG screenshots committed in
   Phases 10–17 (235 MiB in `docs/admin-screenshots/v2` and `v2-preview`; 173 MiB only in the
   history); the owner chose not to rewrite `main` now (2026-12-14).
7. **Uzbek apostrophes** (cd44393): in the Uzbek strings 236 apostrophes became U+02BB (oʻ, gʻ)
   and 14 U+02BC (the tutuq belgisi and suffixes on foreign words: maʼlumot, eʼlon, qatʼiy,
   taʼsir, Webhookʼlar, iPhoneʼda, APIʼsiga, Safariʼning); `TestUzbekApostrophes` keeps it so.
   The owner confirmed U+02BC for the tutuq belgisi (2026-12-14): it stays and is not "fixed"
   into U+02BB later (ADR 0019, `TestUzbekApostrophes`).
8. **Follow-ups**, on `docs/release-follow-ups` with the Phase 16–18 ones: sign-in limits per
   account and per IP (higher per IP, for schools and offices behind NAT); `main`'s history size
   (noted, no rewrite now); the QoE beacon of a page being left (after Phase 19 is merged and
   stable).

### Independent review (2026-12-14)
A read-only review of `main...feat/oqim-admin-ui` at 79f1146 (security, upload and Finder,
player, accessibility and Uzbek text, tests): no merge blockers. The owner chose eight items to
fix before the merge, each with a test, one commit each:

| # | Fix | Commit | Test (fails without the fix) |
|---|---|---|---|
| 1 | The top level is a drop target again while browsing (the path above the heading at the top level too) | 7508758 | `TestFinderRootDropTarget`; `finder_e2e`, `views_e2e` drag onto it (tree, columns) |
| 2 | A throttled sign-in audits only an address sign-in would read (≤ 254 bytes) | 11b1338 | `TestLoginRateLimitPerIP`: a 1 MiB "e-mail" |
| 3 | A selected column item's state keeps its pill colours (was 1.1–1.2:1) | 7f580df | `views_e2e`: 7.15:1 in light and dark, three browsers |
| 4 | Copy buttons show and announce copied / refused; refused selects the text | 2d8e98e, 4154b99 | `oqim_e2e`: label, `#copy-status`, key, selection; 7.68 / 6.78 / 8.31:1 |
| 10 | A repeated e2e check keeps every result (`e2e/e2e_results.record`) | 1c5926f | `e2e/e2e_results_test.py`, run by `make test` |
| 16 | The invite form keeps a well-formed token after a refusal that leaves the link valid | 5da178f | `TestInvites` retries with the token from the form |
| 19 | Turning 2FA off: the IP's attempt budget, the account lockout, a code works once | 94b868f | `TestDisable2FAGuarded` |
| 20 | A failed upload create answers "internal error"; the log keeps the error | 5cb06a2 | `TestUploadCreateInternalError` |

`make test` with the throwaway Postgres: 613 tests passed, 2 skipped (`deploy/nginx`, which need
`TEST_NGINX_IMAGE`; CI's nginx job runs them), 0 failed; `make lint` 0 issues; both before every
commit. `make e2e-admin` in Chrome, Firefox and WebKit:
- First run (5cb06a2): 8 of 10 suites. Both failures were test bugs, root-caused with a
  deterministic repro on an isolated stack (Firefox):
  - `oqim`, WebKit: the new copy step signed in from the proxy's address, the 12th sign-in from
    it over the three browsers, over the budget of 10 (`login.rate_limited` in the audit log).
    Ten refused sign-ins, then the step: the old one fails 3 of 3, with its own `X-Real-IP` it
    passes 3 of 3 (d5db9a5).
  - `sidecar_upload`, Firefox: "downloadable font: download failed … status=2152398850": the
    tracks tab's language lists (Azərbaycanca, Қазақша) need the latin-ext and cyrillic-ext
    subsets, Firefox asks for them after the load event, and the suite's next `page.goto` cut the
    download. Latin-ext held and the tab left as soon as Firefox asks: the same error 5 of 5;
    `goto()` waiting for `document.fonts.load()`, the font 1.5 s late: no error 5 of 5 (87e387d).
- Final run (87e387d): all ten suites, 730 checks (finder 123, views 114, upload_manager 42,
  upload_reload_small 27, folder_upload 48, sidecar_upload 27, admin 54, test_links 61, oqim 207,
  brand 27). In it the refused copy was measured during the button's colour transition (the
  copied green in all three); fixed in 4154b99, then `oqim` again: 207 of 207, 8.31:1 measured.

After the merge, in this order (owner, 2026-12-14): the player PR (native HLS token renewal
retried with backoff, `player.js:199-215`, and the QoE beacon of a page being left); a follow-up
PR with review items 5, 6, 7, 8, 9, 11, 12, 13, 15, 17; the nice-to-haves (14, 21–25) into
ROADMAP.

### Phase 19 — Done when (verified 2026-12-13)
| Criterion | Evidence |
|---|---|
| Every page in the new design | `make e2e-shots`: 28 scenes (every page, the four Videos views, menu, quick look, collapsed sidebar, drawer, the video page's three tabs, upload queue and widget, sign-in and 2FA, 404) in Chrome, Firefox and WebKit, desktop and phone, light and dark — 300 shots, every check passed (2026-12-13: Chrome 405, Firefox 401, WebKit 401; about 4,530 texts per browser, lowest contrast 4.67:1, layout shift 0); eight key scenes in `docs/admin-screenshots/v4/`, the full set as the `admin-screenshots-v4` CI artifact; index with the mockup board per scene and the differences |
| Behaviour kept; Go and every e2e pass in Chrome, Firefox and WebKit | `make test` (throwaway Postgres) all ok, `make lint` 0 issues. `make e2e-admin` on the final tree in Chrome, Firefox and WebKit (checks of the three together), 2026-12-14 on 44f53f2: all ten suites passed, 709 checks (finder 120, views 105, upload_manager 42, upload_reload_small 27, folder_upload 48, sidecar_upload 27, admin 54, test_links 61, oqim 198, brand 27). The run before it (2026-12-13, 23:47, the same product code) passed 8 of 10; its two failures were another project's load on the machine (finder) and a test bug in WebKit (admin, fixed in 44f53f2), review item 5. The first run's two failures were root-caused, not run again until green (review, above): the 2FA focus race (d42dd13) and the upload_manager reload trigger (0cf6cd4); then `admin`, `oqim` and `upload_manager` passed 10 runs in each browser, `upload_reload_small` 10 runs in each browser, and `admin` with the 2FA step as a user types it 10 runs in each browser (it fails in all three against the old `admin.js`). `e2e/run_lock_stack.sh` with `PLAYER_E2E=1` (`player.js` changed): `hls_lock_e2e` ok in all three, `player_e2e` ok on desktop Chrome, Firefox, WebKit, Pixel 7 and iPhone 15 |
| No inline style or script, no external requests | Go: every page and every Videos view rendered and checked for `<script>` bodies, `on*=` handlers and `style=` (d389246); `oqim_e2e`: no request to another origin on any page in the three browsers; no console error, CSP violations included, in any of the 300 shots (apart from the stylesheet WebKit refuses for every Playwright screenshot, the test's own) |
| Brand name and logo from config; TOTP issuer separate | `TestLoadBrand`, `TestImageType`, `TestBrandAndIssuer` (escaped name in titles, sidebar, sign-in; issuer default and `TOTP_ISSUER`); `brand_e2e` 27/27 with `BRAND_NAME="Sinov Markaz"` and a probe logo: neither "Oqim" nor "media-service" on the page |
| Logo responses with the strict CSP (tested) | `TestBrandFileHeaders`; `brand_e2e` opens the probe SVG directly: neither its `<script>` nor its `onload` runs, while the same bytes without the policy do (control) — in all three |
| "Oʻzbekiston, gʻalaba" without a fallback font in all three | `oqim_e2e` fonts: each character's advance and ink box against three fallbacks (with a control that they differ), Chromium also reports the font used; with U+02BB/U+02BC removed from the served subset the check fails in every browser |
| Sidebar 232/76, state in `ui_prefs`, 400 ignored (tested) | `TestThemeAndSidebar`, `TestSidebarPrefStoredOnlyWhenCollapsed`; `oqim_e2e`: widths 232/76, the state survives a reload and another session, a 400 for the key leaves no error, no message and keeps `admin_sb` |
| Variant A: blur and a plain fallback | `oqim_e2e`: the card blurs where `backdrop-filter` is supported and is solid under `prefers-reduced-transparency` (Chromium) |
| Focus, reduced motion and AA | `oqim_e2e`: Tab through each page reaches 27–30 stops, each with a visible ring of at least 3:1; with `prefers-reduced-motion` nothing moves (34 animations or transitions without it). `oqim_shots.py`: AA contrast on every text of all 300 shots |
| Frame-time limits met in all three; numbers recorded | `e2e/scroll_perf.py`, 5,000 videos, 3 × 300 frames per variant, 2026-12-13: p95 Chrome 16.7 ms and Firefox 17.1 ms in list and grid (limit 20), WebKit list 34 (limit 40) and grid 38 (limit 70); with the sidebar collapsed the same (WebKit 35 / 38); no frame over 50 ms in Chrome or Firefox, at most 2 of 900 in WebKit. The rejected fixed glow layer: WebKit grid p95 71, 853 of 900 frames over 50 ms. Every variant in the table in ADR 0019 |
| Screenshots with an index in `docs/admin-screenshots/v4/` | `v4/README.md` and eight key scenes (Chrome, desktop, light, WebP); the full set is not in git (review): the `admin-shots` workflow uploads it for every pull request that changes the admin panel |
| ADR 0019 | `docs/adr/0019-oqim-admin-design.md` |
