# ADR 0019 — The admin panel in the "Oqim" design

- Status: accepted
- Date: 2026-12-13
- Phase: 19 (`feat/oqim-admin-ui`)
- Supersedes: ADR 0011 "Design" (system font stack, no decorative gradients, sidebar state in a
  cookie, Fluent Emoji 3D icons) and ADR 0017 §5 where it allowed blur on the upload widget and
  the context menus.

## Context
The owner commissioned a new look for the admin panel, "Oqim": 17 mockups in `design/oqim/`
(sign-in, shell, overview, videos, video page, upload and widget, users, API keys, webhooks,
audit, account). They are design-canvas files that need the canvas runtime (`support.js`), which
was not delivered, so they were read as HTML source and rebuilt in Go templates + htmx; the owner
compares the v4 screenshots with the canvas (eight key scenes in `docs/admin-screenshots/v4/`, the
full set as a CI artifact, §10). The plan was approved on 2026-12-13 with
eight decisions (below) and four changes from the owner: both Uzbek apostrophes in the font
subsets with a test, a TOTP issuer that does not follow the brand, a strict policy on logo
responses with a test, and the new JavaScript silently ignoring a 400 for the new preference.

Constraints unchanged: behaviour and tests of Phases 10–18 stay (roles, 2FA, invites, upload
manager with `hx-preserve`, the four views, density, keys 1–4, hover frames, `ui_prefs`), the
CSP stays strict (no inline script or style, no external origins), no migration, Uzbek first,
and the frame-time limits of ADR 0017.

## Decisions

### 1. Mockups are a reference, not code
- `design/oqim/*.dc.html` are kept unchanged as the reference. Nothing is copied from them: they
  use inline styles and the canvas runtime. Pages are the existing templates with new markup and
  one stylesheet.
- What the mockups show but the backend does not have (view statistics, transcode percentage,
  a failure reason on cards, an audit tenant filter, invites by e-mail, …) is not faked; it is
  listed in ROADMAP Phase 19 "Keyinga qoldirilgan ishlar" in the owner's priority order. Rule
  used: an existing query may be shown in a new place (e.g. audit entries on the overview); new
  SQL, parameters, endpoints or data are follow-ups.

### 2. Brand from config; the TOTP issuer stays separate
- `BRAND_NAME` (default "Oqim", ≤ 40 characters, no control characters) names the panel in page
  titles, the sidebar and the sign-in pages; the wordmark is lower-cased by CSS (decision 6).
  `BRAND_LOGO_FILE` / `BRAND_ICON_FILE` (SVG, PNG or WebP recognised by content, ≤ 256 KB, checked
  at start) replace the built-in mark and favicon.
- `/admin/brand/logo` and `/admin/brand/icon` answer with `Content-Security-Policy: default-src
  'none'; style-src 'unsafe-inline'; sandbox` and `X-Content-Type-Options: nosniff`: an SVG opened
  directly is a sandboxed document without script on the admin origin. `e2e/brand_e2e.py` serves a
  probe SVG that tries to navigate from a `<script>` and from `onload`: under the policy neither
  runs; the same bytes without it do (the control).
- `TOTP_ISSUER` (default `media-service`, the previous value) names the account in authenticator
  apps. It does not follow `BRAND_NAME`: the name is not trademark-checked yet, and changing an
  issuer relabels every user's entry.

### 3. Fonts are ours, and draw Uzbek without a fallback
- Inter (variable, 400–600 used) and Space Grotesk 600 (headings, numbers) as the unmodified
  Google Fonts woff2 subsets with their OFL texts, vendored by `web/admin/vendor_fonts.py`, which
  checks every download's sha256 and fails unless every character the UI relies on is in the
  subset that serves it — Uzbek Latin oʻ/gʻ with U+02BB and the U+02BC apostrophe among them.
  No CDN, no external request.
- Fallback faces (Arial / Liberation Sans) carry the web fonts' metrics (`size-adjust`,
  `ascent-override`, `descent-override`), so text does not move when a web font arrives; the
  e2e measures the layout shift of cold page loads.
- `e2e/oqim_e2e.py` checks in all three browsers that "Oʻzbekiston, gʻalaba" and "Maʼlumotlar"
  are drawn by the web fonts and no fallback (each character's advance and ink box against three
  fallbacks, with a control that the fallbacks differ; Chromium also reports the font used). With
  the apostrophes removed from the served subset, the check fails in every browser.
- The Uzbek UI strings write the letters oʻ and gʻ with U+02BB and the tutuq belgisi (and the
  apostrophe joining a suffix to a foreign word, "Webhookʼlar") with U+02BC, not the ASCII
  apostrophe (owner, Phase 19 review). Only the strings change: identifiers, keys, URLs, code and
  test selectors keep their quotes. `TestUzbekApostrophes` fails on an ASCII or typographic
  apostrophe in an Uzbek string and on U+02BB anywhere but after o or g.

### 4. Tokens: light from the mockups, dark derived, AA where the mockups were not
- One set of CSS variables with `light-dark()`; the dark theme is ours (decision 3). The theme
  stays per user (Tizim / Yorugʻ / Qorongʻi), now on the Account page.
- Deviations from the mockups for WCAG AA, each measured on the page with the real background:
  the primary button keeps `#356af2 → #2563eb` (the mockup's `#4f80ff` gives white 3.58:1);
  danger `#b91c1c`, links `#1d4ed8`, control borders `#64748b` (3:1 for non-text), the focus ring
  `#2563eb` light / `#a5c0ff` dark; on the sign-in card the link colour is lightened to `#b4c9ff`
  and the field and code-box borders are stronger than the mockup (they hold 3:1 even over a
  glow's centre). Status pills have no dots; River and webhook states map to the four tones.
- The sidebar is solid `#0c1224` in both themes. The mockup's `rgba(12, 18, 36, .78)` turns
  slate over the light page, where its muted labels (`#94a3b8`) measure 3.83:1; solid, 7.26:1.
- Accent text placed straight on the page rather than on a card (the video page's active tab)
  uses `--primary-page`, `#1e40af` in light: `#1d4ed8` measured 4.47:1 where the violet glow is
  strongest, `#1e40af` 5.82:1. Dark keeps `#8fb0ff`.
- The background glows are three radial gradients on one `body::before` layer (§7).

### 5. The shell
- The sidebar is 232 px, 76 px collapsed; every item has a Lucide icon; logout sits at the bottom
  under the account block (decision 2). The width is not animated (5,000 rows would be laid out
  again every frame); only the labels fade.
- The state is `ui_prefs.sidebar_collapsed`, saved only when true. The previous release's strict
  decoder rejects unknown keys, so after a rollback only people with a collapsed sidebar get
  default preferences there. The new script ignores a 400 for the key silently (no error, no
  message) and keeps the state in the old `admin_sb` cookie instead; the server reads that
  cookie for one release (decision 8) and the script deletes it once the preference is saved.
- No top bar on desktop: language and theme moved to the Account page (decision 1; the language
  links stay on the sign-in pages). Phones keep a compact bar and the drawer.
- After a boosted page change the focus goes to `<main>` once htmx has settled the new content
  (20 ms after the swap) — unless the focus is already inside the new page: an `autofocus` field
  (the 2FA code field after "Yoqish", focused by the browser or by htmx) or a user who got there
  first keeps it, scrolled into view. Moving it anyway lost a code typed at once in every browser
  (Phase 19 review in PROGRESS).
  Moving it regardless lost the keys typed in between (PROGRESS, Phase 19 review).

### 6. Sign-in: variant A ("LoginGlass")
- Signed-out pages (sign-in, 2FA code, invite, their errors) are always dark: the brand above a
  glass card, the language switch below. The card is the one place besides `<dialog>` that blurs
  (`backdrop-filter` inside `@supports`, solid without it and under
  `prefers-reduced-transparency`). The data-location claim from the mockup is not shown — it
  depends on the deployment (decision 7). The wordmark is lower case (decision 6).
- The 2FA code is one real `<input>` (numeric, `one-time-code` autofill, `aria-describedby`)
  lying invisible over six boxes that show its digits: paste ("123 456"), autofill and screen
  readers use the field; without JavaScript it is the plain field. "Orqaga" posts
  `/admin/login/cancel`, which ends the password-only session.

### 7. Performance: no blur where things scroll
- No `backdrop-filter` on the sidebar, the page header and toolbar, cards, tables, the upload
  widget or context menus (decision 4; stricter than ADR 0017 §5). Glass is a translucent fill.
  Blur only on the sign-in card and modal dialogs, with a solid fallback.
- **The glows scroll with the page.** On a `position: fixed` layer they made Playwright's WebKit
  (software painting) repaint the whole page every scrolled frame: the 5,000-card grid's p95 went
  from about 40 to 71–87 ms, with nearly every frame over 50 ms (§ Verification). The layer is
  `position: absolute` from the top of the page instead, as tall as the page but at most
  `108vh + 400px`, so the bottom glow is not cut off in a line under the first screen and
  nothing adds scrolling.
- The sticky sidebar is on its own compositing layer (`will-change: transform` on desktop). In
  WebKit a non-sticky sidebar would halve the grid's frame time (§ Verification); it stays sticky
  because the navigation and the upload widget's place depend on it, and real Safari composites
  on the GPU.
- Cards lift with `transform` only; the hover shadow lives on a `::after` that exists only while
  hovered (a resting invisible shadow on 5,000 cards cost Chrome p95 33 ms).

### 8. Icons: Lucide only
- One inline SVG sprite of Lucide icons (ISC, pinned `lucide-static` tarball by sha256), vendored
  by `web/admin/vendor_icons.py`. Empty states and placeholders use a line icon in a tinted tile.
  The Fluent Emoji 3D set and its helpers are removed; a test fails if `static/icons3d` returns.

### 9. Pages
- **Overview:** stat cards (videos with the ready count, failures in 24 h, jobs waiting with the
  running count, storage with sources · HLS; platform admins also tenants); status bars in one
  subgrid instead of the mockup's views chart (no view statistics); "Navbat va xatolar" with job
  counts and up to five transcoding, three waiting and five failed videos from the existing search
  query (run only when the status counts say there are any); "Soʻnggi faoliyat" with the newest
  audit entries — rendered only with the audit permission, checked on the server.
- **Videos:** breadcrumb and folder name, search, the four views as a labelled segmented control,
  status chips (radio buttons, the same `status` parameter, no counts — decision 5), the rest in a
  "Filtrlar" popover. Cards are glass without a resting shadow (ADR 0017 §6).
- **Video page:** player and details side by side; tabs Umumiy · Til va subtitrlar · Embed (the
  test links); the mockup's header button for copying the embed link is left out (the Embed tab is
  right below) and "Statistika" waits for data.
- **Upload:** the drop zone is not a control (it held two buttons); the buttons are the keyboard
  way in and a click on the empty area still opens the picker. The widget is one solid card.
- **Users, API keys, webhooks, audit, account, tenants, errors:** tables in a glass card that
  stack into labelled rows on phones (several-part values wrapped so they stay together), avatar
  initials in six tones (white text ≥ 4.6:1), the API names (events, scopes) in their own case.
  Audit: quick periods (Hammasi / Bugun / 7 kun / 30 kun) computed in the panel's time zone, and
  the date filters now start the day in that zone too (they used the server's zone). Webhook
  endpoints still come from the API (no "+ Endpoint" button).
- `html/template` escapes a value placed after `?` in an `href` as one query value, so the audit
  "Older" link only worked through `hx-get`; links are built as whole URLs now.

### 10. Screenshots: key scenes in git, the full set as a CI artifact
- Git keeps the index and eight key scenes (Chrome, desktop, light, WebP at quality 90; 564 KB
  in all). The full set — every scene in the three browsers, desktop and phone, light and dark:
  300 PNG files, about 78 MB — would enter the history again with every redesign (the first v4
  commit added 41 MB, Firefox's and WebKit's as WebP, and was dropped from the branch before it
  was pushed). The `admin-shots` workflow makes the set for every pull request that changes the
  admin panel, and on demand, as the `admin-screenshots-v4` artifact (kept 90 days);
  `make e2e-shots` makes it locally (owner, Phase 19 review).

## Consequences
- No migration and no required environment change; `BRAND_*` and `TOTP_ISSUER` are optional.
- Rolling back to the previous release: everything renders; people with a collapsed sidebar get
  default preferences there (the old decoder rejects the new key), the rest keep theirs.
- The stylesheet grew (one file, cached, versioned URL). Fonts add ~60 KB on the first visit
  (the Latin subsets are preloaded, the others load only for text that needs them).
- WebKit's software-painted grid stays the slowest case; the numbers below are relative, from one
  machine.

## Verification
- Go: every page renders without inline script, event handler or style attribute (all pages,
  every Videos view, the video page, 404); brand headers, issuer, preferences (204, 400, legacy
  cookie), roles (the overview's activity per role), audit periods and date parsing in the panel
  zone, long dates; `make test` and `make lint`.
- Browser suites on the isolated stack (`e2e/run_admin_stack.sh`, now optionally with a
  transcoding worker), Chrome, Firefox and WebKit: `oqim_e2e` (fonts, sidebar, phone drawer,
  sign-in and 2FA boxes, keyboard focus, reduced motion, no foreign requests), `brand_e2e`,
  `finder_e2e`, `views_e2e`, `upload_manager_e2e`, `upload_reload_small_e2e` (a reload while
  only whole small files are on their way, made deterministic), `folder_upload_e2e`,
  `sidecar_upload_e2e`, `admin_e2e` (2FA turned on by a user who types the code at once, the
  focus rule of §5; sign-in with the code to a transcoded, playing upload), `test_links_e2e`; `make e2e-admin` runs them all. `oqim_shots.py`
  makes the v4 screenshots with AA contrast on every shot (`make e2e-shots`, the `admin-shots`
  workflow). `upload_reload_big_e2e` (opt-in): a 2 GiB upload continues after a reload. Results
  in PROGRESS.
- Frame times: `e2e/scroll_perf.py` on the isolated stack with the 5,000-video folder of
  `e2e/finder_seed.sql`, every variant switched in place on the same page, 3 × 300 frames each in
  rotated order (2026-12-13, one machine, nothing else running). p50 / p95 in ms; in brackets the
  frames over 50 ms of 900. Limits (ADR 0017): Chrome and Firefox p95 < 20; WebKit list < 40,
  grid < 70.

| View, variant | Chrome | Firefox | WebKit |
|---|---|---|---|
| **list**, as shipped | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 29 / 34 (1) |
| list, sidebar collapsed (76 px) | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 30 / 35 (2) |
| list, pointer resting over the items | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 31 / 36 (0) |
| list, upload widget on screen | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 38 (1) |
| list, opaque items (no translucency) | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 30 / 35 (0) |
| list, sidebar without its own layer | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 33 / 40 (2) |
| list, sidebar not sticky | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 27 / 33 (0) |
| list, glows on a fixed layer (rejected) | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 40 / 47 (5) |
| **grid**, as shipped | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 38 (0) |
| grid, sidebar collapsed (76 px) | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 38 (0) |
| grid, pointer resting over the items | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 37 (0) |
| grid, upload widget on screen | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 40 (0) |
| grid, opaque items (no translucency) | 16.7 / 16.8 (0) | 17.1 / 17.1 (0) | 32 / 38 (0) |
| grid, sidebar without its own layer | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 32 / 37 (1) |
| grid, sidebar not sticky | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 16 / 20 (0) |
| grid, glows on a fixed layer (rejected) | 16.7 / 16.7 (0) | 17.1 / 17.1 (0) | 59 / 71 (853) |

  Chrome and Firefox keep the display's frame rate in every variant. In WebKit only the fixed
  glows break a limit; translucency, the pointer and the widget cost little; a sidebar that is
  not sticky would halve the grid's frame time (§7).
- Fonts: the layout shift of a cold load of the sign-in page, the overview, Videos and Users in
  Chrome while the web fonts arrive is 0 on each (the check allows up to 0.01).

## Alternatives considered
- **Copying the mockup HTML.** Inline styles and the canvas runtime break the CSP; rebuilding
  keeps one stylesheet and the existing templates.
- **Glass (blur) on the sidebar, toolbar and widget like the mockups.** ADR 0017 measured blur on
  a scrolling bar as janky in Firefox; translucent fills look close and cost nothing.
- **A fixed background layer.** Simplest, and how the mockups behave, but WebKit repaints the
  page every frame (§7).
- **The issuer following the brand.** Rejected by the owner until the name is checked.
