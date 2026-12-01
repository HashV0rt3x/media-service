# ADR 0013 — Kinescope-compatible API (VOD core) and importer

- Status: accepted
- Date: 2026-12-02
- Decisions D1–D8 approved by the owner (docs/PROGRESS.md, Phase 14)

## Context
Customers already integrated with Kinescope (MyRobo first) must be able to switch to us by
changing only base URLs and the API token, and keep their existing video/project/folder ids. The
interface is taken from the public documentation only (docs/kinescope-compat/contract.md, with a
source URL per section); no Kinescope code, CSS, assets, logos or texts are used, and our product
UI does not use the name. Our own security rules (docs/ARCHITECTURE.md) must stay on.

## Decision

### Architecture
- `internal/kinescopecompat` serves three hosts (`COMPAT_API_HOST`, `COMPAT_UPLOADER_HOST`,
  `COMPAT_PLAYER_HOST` [+ `COMPAT_PLAYER_SCRIPT_HOST`]) selected by `Host` in the API process
  (`httpapi.hostSwitch`); requests for these hosts never reach native routes. Handlers only
  translate: rules stay in `internal/video`, `internal/folder` (extracted from the admin panel),
  `internal/tracks` and `internal/webhook`.
- Contract first: `contract.md` → hand-written `kinescope-compat.yaml` (no official spec
  exists) → contract tests that validate every response of every operation with kin-openapi
  (test-only dependency, D3 — widened to "test and build tools only" by ADR 0014; a test fails
  if a command links it).
- Status mapping in a leaf package (`kstatus`) used by views, list filters and webhooks. Every
  state transition publishes an internal `video.status_changed`; Kinescope-format webhook
  endpoints get `media.update.status` only when the mapped status changes.

### Data (D1, D5)
- A project is a root folder with `kind = 'project'` (privacy on projects only); videos and
  folders outside every project form a virtual "Default" project (UUIDv5 of the tenant).
  Deleting a non-empty project/folder is refused with 409 (D5).
- Every public video id — own ids (trigger) and imported aliases — shares one primary key in
  `video_public_ids`, so an alias can never collide with any video's id or alias in any tenant.
- Compat tokens are random v4 UUIDs (the format clients expect), stored as SHA-256, compared in
  constant time, scoped read/write/delete by HTTP method, revocable, audited.
- Kinescope webhook Basic-auth passwords must be sent, so they are AES-GCM sealed with
  WEBHOOK_ENCRYPTION_KEY (associated data binds tenant and purpose) and never returned.

### Status and links (D2, D6)
- `compat_strict_done` (default off): fast publish reports `done` with progress < 100; strict
  reports `processing` until every quality is ready.
- `hls_link`: short-lived signed by default. `compat_stable_hls_link` (default off) returns
  `https://<player>/<id>/master.m3u8`, which 302-redirects (no-store) to a fresh signed URL on
  every request, checks privacy domains against Origin/Referer when present, is rate-limited per
  IP and per video, and is logged. **Trade-off:** anyone holding the stable link can play the
  video while it exists — the same exposure as Kinescope's long-lived link, weaker than our
  signed links. Requests without Origin/Referer (native apps) are allowed, so domain lists do
  not protect a leaked stable link. Turn it on only for customers that store `hls_link`.

### Token-less player pages (D7, D8)
- Kinescope `embed_link`/`play_link` have no token. `compat_tokenless_embed` (default off,
  platform admins only, audited) allows token-less pages for one tenant. Off: nothing plays
  without our signed token. On: `anywhere` plays directly and in any page; a domain list plays
  only in an iframe on those domains (Sec-Fetch-Dest not contradicting, Referer host on the list,
  CSP frame-ancestors with the same list) and never directly; `nowhere` never.
- **Security differences:** a token-less view has no viewer identity — the moving watermark
  shows the tenant's name (plus the burned-in logo), so a leaked recording cannot be traced to a
  viewer; customer pages must send a Referer; header checks stop browsers, not a scripted client
  that forges Referer/Sec-Fetch — it gets the same short-lived signed media URLs a viewer would
  (Kinescope's model has the same limit). MyRobo will run with the switch on during the pilot.
- Media URLs in pages stay signed and short-lived; the native token-gated embed is unchanged.
- The IFrame API (`/latest/iframe.player.js`, global `onKinescopeIframeAPIReady` as an
  interface identifier only, D4) and the in-page script are ours; they talk over our own
  versioned, origin-checked postMessage protocol (the original is undocumented), so customer
  pages load our script.

### Uploads and replacement
- `/v2/init` returns a separate random upload id (24 h, single use, no token — the URL is the
  capability, as documented) served by a second tusd instance on the same store; `/v2/video`
  takes raw bodies, `X-Video-URL` (downloaded by a job through `internal/fetch`: public
  addresses only, checked after DNS and on every redirect, size and time limits; YouTube refused)
  and `X-Replace-Video-ID`.
- Replacement encodes into versioned rendition directories (`v<N>/360p/…`) while the current
  version plays, then switches renditions, master playlist and duration in one transaction;
  old directories go through the existing delayed garbage collection. Accepted limits: the new
  version has muxed audio; videos with separately uploaded audio languages cannot be replaced;
  only `done` videos.

### Importer
- `mediactl import kinescope` reads with the customer's token (GET only, rate-limited, retries
  per the documented guidance), checks all ids and aliases first and stops on any collision
  before writing, is a dry run unless `--apply`, records each item in `import_items` (resumable,
  idempotent), keeps project/folder/video ids, adds numeric and base58 aliases, downloads the
  original (or best) file through the SSRF-safe fetcher and lists videos without a download link.

## Consequences
- Differences from Kinescope are listed in contract.md §15; open points that need a real account
  in §16 (owner item 21). Out-of-scope features answer 501 / 501501.
- New attack surface: three public hosts, token-less pages for opted-in tenants, URL fetching.
  Each is covered by tests (tenant isolation on every route, the D7/D8 matrix in Go and in three
  browsers, SSRF cases).
- Our data model gained small, general features (video description/tags/privacy, poster list,
  subtitle order, versioned renditions, explicit ids) that native APIs may use later.
