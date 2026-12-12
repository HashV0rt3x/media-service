# ADR 0018 — HLS link hardening: origin lock, app links, short links with refresh

- Status: accepted
- Date: 2026-12-12
- Phase: 18 (`feat/hls-link-hardening`)

## Context
Media is delivered by nginx from signed paths, `/hls/<token>/<expires>/<video>/<file>`
(ADR 0005): the token is `base64url(md5("<expires>:<video>:<secret>"))`, checked by
`secure_link`. Anyone who copies such a link from the browser's developer tools can open it in a
tab, in VLC or in another site's player until it expires (4 hours by default). The owner asked to
stop that casual sharing: links should work only when our player loads them. The goal is not to
stop a determined downloader — the answer for that is DRM — and the change must not break playback
for anyone while it is off.

Constraints: stock nginx (no njs, no extra modules), the pilot (MyRobo) plays through the
Kinescope-compatible player page, iPhones must keep working, and the MyRobo VPS is deployed by the
owner.

## Decisions

### 1. The link's mode is part of its signature
- Three link forms: open `/hls/<t>/<exp>/<video>/…` (unchanged), locked `/hls/<t>/<exp>/l/<video>/…`
  and app `/hls/<t>/<exp>/a/<video>/…`. For `l` and `a` the MD5 input is
  `"<exp>:<video>:<mode>:<secret>"`, so the mode cannot be changed or dropped without the secret
  (tested: a tampered or removed mode is 403, an unknown mode 404).
- nginx accepts all three forms. Deploy order: nginx first, then the API (an old nginx would 404
  the new forms); rollback: API first, then nginx.

### 2. The origin lock: Fetch Metadata, checked by nginx
Only `l` and `a` links are checked; open links behave exactly as before. A request passes when:
- `Sec-Fetch-Site: same-origin` and `Sec-Fetch-Dest` is `empty` (hls.js, fetch), `video`, `audio`
  or `track` (native media element), or `image` for `.jpg` files (posters, preview frames); or
- the link is an app link (`a`) and both headers are absent (native apps, smart TVs, VLC, curl —
  clients that do not send Fetch Metadata).

Everything else is 403: a link opened in a tab (`none`/`document`), another site's player or
script (`cross-site`, `same-site`), an iframe, an `<object>`. Browsers set these headers
themselves; a page's script cannot forge them. 403 answers keep the CORS headers; responses to
`l`/`a` links carry `Vary: Sec-Fetch-Site, Sec-Fetch-Dest`. The rules are three nginx `map`s
(`$hls_fm_refuse`); the Go/nginx test runs the real image with curl through every combination of
mode × file kind × site × destination.

### 3. A tenant setting, off by default
`tenants.hls_origin_lock` (default `false`): set by platform admins only (tenant page, or
`mediactl tenant set-hls-lock --id ID --on|--off`), audited with the value before and after.
The setting decides the mode at the moment a link is minted; links already issued keep their mode
until they expire. It stays off in production until it has been checked on real iPhones
(see Consequences).

### 4. Who gets which link
| Who | Lock off | Lock on |
|---|---|---|
| Pages that run our player: embed page, compat player page, admin previews | open | locked |
| `POST /v1/videos/{id}/playback-token` with `kind: "web"` (default) | open | locked |
| Same with `kind: "app"` (API key only) | open | app |
| Admin "HLS test link" (VPN + session) | open | app, audited (`link_mode`) |
| Compat API: signed and stable `hls_link`, poster redirects | open | open |

- **App links are issued only through an API key** (owner's rule): the refresh endpoints never
  return one — not for a client without Fetch Metadata, not for a native Safari fallback, not when
  the request asks for it (tested on all three hosts). The one exception is the admin test link.
- With the lock on, a web page can play only through our player on our origin: a customer's own
  web player on its own domain is `cross-site` and refused, even with an app link. Native apps use
  `kind: "app"`. This is documented in the customer guide.
- The compat API's links stay open: Kinescope-compatible clients play them in players of their own,
  and the stable `hls_link` is by design a link anyone can play (Phase 14, decision D6).

### 5. Short links and refresh for pages that run our player
- Those pages get links that live `HLS_LINK_TTL` (default 10 minutes, 30 s – 1 h), never longer
  than the page's own credential, and renew them shortly before expiry:
  - embed page: `POST /embed/{id}/refresh` with its embed token;
  - compat player page: `POST /embed/{video_id}/refresh` on the player host with the embed token
    it was opened with or, token-less, with a **page token** (kind `mpv`, HMAC like every token):
    bound to one video, renewed with every refresh (valid for three link lifetimes after the last
    one), and dead `PLAYBACK_TOKEN_TTL` after the first page load — when the page's links used to
    expire. The tenant's token-less switch and the video's privacy are checked again on every
    refresh, so turning either off stops running pages within one link lifetime;
  - admin previews: `POST /admin/videos/{id}/hls-link` (view permission, scope, CSRF).
- The API's `hls_url` keeps its `ttl_seconds` lifetime: players we do not control cannot refresh.
- Refreshes are limited per client IP and per video across all hosts (one shared limiter;
  `HLS_REFRESH_RATE_LIMIT_*`, `HLS_REFRESH_VIDEO_RATE_LIMIT_*`) and counted in
  `hls_link_refresh_total{endpoint,result}`.

### 6. The player
- hls.js: every request goes through `xhrSetup`, which swaps in the current link and renews it
  first when it is within a quarter of its lifetime (at most 2 minutes) of expiry — so a paused
  player does not refresh at all, and an admin preview left open does not keep the session alive.
  One 403 is retried with a fresh link (hls.js retries no 4xx by itself).
- Native HLS (iOS 17.0 and older, some in-app browsers; iOS 17.1+ plays through hls.js with
  ManagedMediaSource): it cannot rewrite its requests, so before expiry — while playing — the
  player swaps the source for a fresh link at the same position (option A). Option B, one link for
  the whole video, was rejected: the server cannot tell a native player from a script.
- A failure that remains after the retry is shown in the viewer's language (uz/ru/en), stops
  further renewals, and is reported once to `POST /embed/{id}/event`: the event, the engine and a
  short sanitized detail, never the link; the request is authenticated by the page's credential
  like a refresh (accepted up to an hour after it expired). The API writes one log line with the
  User-Agent and the tenant's lock, without tokens, and counts
  `player_events_total{event,engine,origin_lock}`.

### 7. The signing secret
- MD5 is what nginx's `secure_link_md5` computes; stock nginx has no HMAC. It is accepted: the
  token is a MAC of a short-lived path under a secret suffix, and forging one needs a preimage,
  not a collision — with a long random secret that is out of reach.
- The secret must be at least 32 random bytes: 64 hex characters, or 43+ characters in another
  encoding, without `"`, `$`, `\` or whitespace. The API refuses to start otherwise, and so does the
  nginx image (`05-secret-from-file.envsh`). Rotation: `docs/deploy.md`.

### 8. Tokens stay out of logs
Fixed while building this phase: the base nginx image's own `combined` access log (query-string
embed tokens, link paths), the error log of missing files under valid links, and malformed
`/hls/` paths. The `hls_json` line gains `mode`, `link` (ok/expired/bad), `fetch_site`,
`fetch_dest`, and the User-Agent only for lock refusals with a valid signature — that is how a
refused iPhone shows up. Residual: nginx prints the request line on upstream errors.

## Consequences
- A copied link no longer plays in a tab, in VLC or on another site (lock on). A determined
  downloader still can: replay the headers with curl, drive a real browser, or record the screen.
  Only DRM (Widevine/FairPlay) addresses that; not in scope.
- iPhone risk: native HLS (AVFoundation) may send its segment requests without Fetch Metadata;
  with the lock on those are refused, and pages never get app links. Hence the lock stays off in
  production until the owner checks real iPhones (iOS 17.1+ through hls.js; iOS 17.0 and older
  natively) — the nginx `ua` field and the player events show such failures.
- An edge proxy or CDN in front of nginx must forward `Sec-Fetch-*` and must not cache `/hls/`
  responses of `l`/`a` links without honouring `Vary`.
- One small POST per viewer about every 8 minutes; on the native path a short stall at each swap.

## Verification
- `deploy/nginx/nginx_test.go` runs the real image and requests every mode × file kind × site ×
  destination with curl (`make test-nginx`, CI job "nginx").
- `e2e/run_lock_stack.sh` runs the API, the worker and the real nginx image with TLS on an isolated
  stack (30-second links) and drives Chrome, Firefox and WebKit (`e2e/hls_lock_e2e.py`): with the
  lock on, the embed page plays past two refreshes and the token-less compat page past one, every
  link locked; a link minted a moment before works for its page and is refused opened in a tab or
  used by another origin's hls.js and fetch; with the lock off all of it plays as before. With
  every media request answered 403, the player renews once, shows the message and sends one
  event, and the API logs one line for it without links or tokens.
- Chrome plays HLS itself when hls.js is blocked: it sends `same-origin`/`video`, and the native
  path plays on through two source swaps with locked links — the closest automated stand-in for
  iOS native playback, which still needs a real iPhone.

## Alternatives considered
- **Referer/Origin checks**: `Referer` is often stripped (`no-referrer`), and `Origin` is absent
  on simple GETs; both are spoofable by non-browsers anyway. Fetch Metadata is set by the browser.
- **Cookies bound to the player origin**: third-party cookie blocking breaks them in iframes.
- **HMAC via njs or a third-party module**: a custom nginx build for little gain over MD5 with a
  long secret (Decision 7).
- **Token in a header**: native players cannot add headers, and segment URLs in playlists must
  inherit the token from the path (CLAUDE.md).
