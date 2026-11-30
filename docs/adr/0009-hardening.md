# ADR 0009 — Hardening: rate limits, secrets, image hygiene, backups

- Status: accepted
- Date: 2026-11-30

## Decision
- **Rate limiting in the API process** (token buckets, 429 + `Retry-After`):
  per API key for `/v1/*` (20 rps, burst 40); a separate per-key bucket for
  `playback-token` (50 rps, burst 200 — an LMS issues one per student page view); per client IP
  for public endpoints (embed page, QoE beacons, uploads: 20 rps, burst 100 — a school NAT may
  hide many students); failed authentication per IP (0.2 rps, burst 10, checked *before* the
  credentials). nginx adds a coarse 50 r/s per-IP `limit_req` in front of the API. HLS delivery is
  not rate limited (signed URLs, NAT). Limits are per replica (in-memory) — acceptable for 1–2
  replicas; a shared limiter (Redis/Postgres) is future work if needed.
- **Secrets from files**: `DATABASE_URL`, `TOKEN_SECRET`, `SECURE_LINK_SECRET`,
  `WEBHOOK_ENCRYPTION_KEY` accept `*_FILE` (Swarm secrets); setting both is an error. nginx reads
  `SECURE_LINK_SECRET_FILE` via an entrypoint hook.
- **Images**: Alpine bases, non-root uid 10001 for app images; thin rebuilds of postgres (gosu →
  su-exec, removing a Go binary with a stdlib CVE; patched libxml2) and nginx (patched libxml2,
  baked config). CI builds all four multi-arch and fails on fixable HIGH/CRITICAL (Trivy);
  `govulncheck` runs on every push.
- **Backups**: `pg_dump -Fc` every 6 h (verified, checksummed, 14 days) + restic snapshots of the
  media volume (encrypted, deduplicated, retention 7d/4w/6m). Restores are scripted and were
  drilled into a separate fresh stack. Recovery point objective: 6 h for metadata.
- **Storage hygiene**: sources of failed videos are purged after 7 days.

## Consequences
- With rate limits per replica, scaling api replicas raises effective limits proportionally.
- Off-host backup targets and alert channels are deployment decisions (Needs Jaloliddin).
