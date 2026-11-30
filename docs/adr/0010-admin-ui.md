# ADR 0010 — Internal admin UI: server-rendered, htmx, hardened sessions

- Status: accepted
- Date: 2026-11-30

## Context
Operators need to run the pilot (tenants, keys, uploads, failed videos, webhooks) without SQL
or the CLI. It's an internal tool with high privileges, so security dominates; there is no
frontend team and no Node toolchain.

## Decision
- **Rendering**: Go `html/template` + htmx 2 (vendored, integrity-checked), embedded with
  `go:embed`, mounted by the API at `/admin`. No SPA, no build step. htmx is configured with
  `allowEval:false`, `allowScriptTags:false`, `selfRequestsOnly:true`, no inline indicator styles.
- **CSP** `default-src 'none'; script-src 'self'; style-src 'self'; … frame-ancestors 'none'` — no
  inline script, style attributes or event handlers anywhere (tested). Player preview reuses the
  embed player assets with a 15-minute signed HLS link and the admin's email as watermark.
- **Accounts**: separate `admins` table (not tenant users); argon2id (64 MiB, t=2, p=2, PHC
  string; `golang.org/x/crypto/argon2` is the only new dependency); optional TOTP (RFC 6238,
  ±1 step, each step usable once, secret AES-GCM sealed with tenant-independent AAD);
  `ADMIN_REQUIRE_2FA` makes it mandatory (on in the Swarm stack). No QR code (would need a new
  dependency): the otpauth:// link opens the authenticator on a phone, or the key is typed.
- **Sessions**: random 256-bit token in `__Host-ms_admin` (HttpOnly, Secure, SameSite=Strict,
  browser-session lifetime); only its SHA-256 is stored; idle 30 min, absolute 12 h; a
  password-only (MFA-pending) session lives 5 min and can only post the TOTP code; sessions are
  rotated on login and password change.
- **CSRF**: per-session token required on every non-GET (form field or `X-CSRF-Token` for
  htmx/fetch) plus a Fetch-Metadata/Origin same-origin check; the login form uses an HMAC-bound
  pre-session cookie (prevents login CSRF).
- **Brute force**: per-IP token bucket on login/TOTP (10, refill 1/90 s) and per-account lockout
  (5 failures → 15 min, TOTP failures count too); unknown accounts do the same argon2 work and
  get the same message.
- **Audit**: every login outcome, lockout, logout, 2FA/password change and every mutation (tenant,
  logo, API key, video retry/delete/upload, webhook resend) is written with admin, target,
  details, success and IP; filterable in the UI.
- **Retry transcode** needed one state-machine change: `failed → uploaded`, only via the admin
  action and only while the source file exists; transcode jobs are now unique only while live.

## Consequences
- Admin over plain HTTP doesn't work in Safari/WebKit (Secure cookies) — by design; dev has an
  HTTPS listener on port 8443 (self-signed certificate created by the compose `prepare` service).
- Single admin role: every admin can do everything (audit log is the control). Roles are future
  work if more operators join.
