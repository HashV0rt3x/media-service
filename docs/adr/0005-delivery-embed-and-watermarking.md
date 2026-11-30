# ADR 0005 — Signed HLS delivery, embed restrictions and watermarking

- Status: accepted
- Date: 2026-11-30

## Context
Videos must play fast (nginx from disk, Go never streams bytes), only through short-lived links,
only on the tenant's own sites, and leaks should be traceable to a viewer. iPhone Safari has
no Fullscreen API for elements: its native video fullscreen shows only the `<video>` layer, so
an HTML watermark overlay disappears exactly when a viewer is most likely to screen-record.

## Decision
**Delivery.** `/hls/<token>/<expires>/<videoID>/<file>`; nginx `secure_link` checks
`base64url(md5("<expires>:<videoID>:<secret>"))`; bad and expired links both → 403. The token
is in the path, so relative playlist URIs inherit it. File names are allow-listed in the nginx
regex (no traversal, uploads unreachable). Playlists `max-age=10` (they grow during fast
publish), segments/init/poster `max-age=1y, immutable`. MD5 is what `secure_link` supports; it
is keyed with a ≥32-byte secret and the signed fields are server-chosen, so collision attacks
don't apply. Links last `PLAYBACK_TOKEN_TTL` (4h, max 24h).

**Embed.** `/embed/{id}?token=<HMAC embed token>` carries video, tenant, viewer and expiry.
CSP: `script-src 'self'` (no inline script; config via `data-*`), `frame-ancestors` built from the
tenant's validated domain list (`'none'` when empty or on any error page).

**Viewer watermark (client side).** Viewer ID text moves every 6–12 s and is re-attached if
removed (MutationObserver). Fullscreen is applied to the wrapper (video + watermark):
- Desktop / Android / iPad: Fullscreen API on the wrapper; native video fullscreen is hidden
  (`controlslist=nofullscreen`).
- **iPhone**: `playsinline`/`webkit-playsinline` keep playback inline; our fullscreen button
  switches to a **CSS fullscreen container** (`position:fixed; inset:0; 100dvh`); the native
  fullscreen button is intercepted (`webkitbeginfullscreen` → `webkitExitFullscreen()` + CSS
  fullscreen). Inside an iframe the player posts `media-service:fullscreen` and the optional
  parent helper `/embed/assets/embed-sdk.js` expands the iframe to the viewport (it only accepts
  messages from the media origin and from the iframe's own window). AirPlay/remote playback
  disabled.

**Burned-in tenant logo (optional, server side).** `mediactl tenant set-watermark` stores a
validated, re-encoded PNG under a content-addressed key; the worker overlays it in every
rendition (position, opacity, scale per tenant) via `filter_complex`, reading it with the
`png_pipe` demuxer only.

## Trade-offs
- The client watermark identifies the viewer but is a deterrent, not DRM: a determined user can
  strip it with devtools or record the screen with the frame cropped. Without the parent helper
  the iPhone CSS fullscreen fills only the iframe. Browser-native PiP/fullscreen paths we can't
  intercept (e.g. Firefox's video fullscreen menu) can still hide it.
- The burned-in logo cannot be removed by the viewer and survives screen recording, but it is
  the same for every viewer (identifies the tenant, not the leaker). Per-viewer burn-in would need
  one encode per viewer — not feasible; forensic (A/B segment) watermarking is a possible future.
- Burn-in costs a little encode CPU, applies only to videos transcoded after it is set (no
  re-encode of the library), and the poster stays clean.
- Changing the logo writes a new key, so in-flight jobs keep a consistent logo.
