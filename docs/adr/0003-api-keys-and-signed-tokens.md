# ADR 0003 — API keys, upload tokens and embed tokens

- Status: accepted
- Date: 2026-11-30

## Context
Tenants (e.g. an LMS backend) call the API server-to-server. Browsers must be able to upload
directly (teachers) and play videos (students) without ever seeing the tenant's API key.

## Decision
- **API keys** `msk_<12 hex prefix>_<32 random bytes base64url>`. The prefix is stored in clear
  (unique index) for lookup; only `SHA-256(key)` is stored and compared with
  `crypto/subtle.ConstantTimeCompare`. Unknown prefixes still perform a dummy comparison.
  A fast hash is fine because keys have 256 bits of entropy (no brute-force surface).
  Keys are created with `mediactl apikey create` and printed exactly once.
- **Signed tokens** `"<kind>.<base64url(json claims)>.<base64url(HMAC-SHA256)>"` with
  `TOKEN_SECRET`. The kind (`mut` upload, `met` embed) is part of the MAC input, so one kind can't
  be replayed as another. Claims: video id, tenant id, optional viewer id, expiry.
  - Upload token: returned by `POST /v1/videos`, valid `UPLOAD_TOKEN_TTL` (24h), accepted by
    `/v1/uploads` for that single video only.
  - Embed token: returned by `POST /v1/videos/{id}/playback-token` (Phase 5).
- Revocation: API keys can be revoked (`revoked_at`). Tokens are short-lived and not revocable
  individually; rotating `TOKEN_SECRET` invalidates all of them.

## Consequences
- No session state; tokens verify with one HMAC.
- Leaked upload token = one video can be (re)uploaded until it leaves `created/uploading`.
