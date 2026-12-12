# ADR 0016 — Persistent upload manager and Finder-style video browser

- Status: accepted
- Date: 2026-12-12
- Phase: 16 (`feat/upload-manager-finder`)

## Context
Uploading a course (tens of videos in nested folders) used to tie the user to the Upload page:
any navigation was a full page load that cancelled every upload. The Videos page was a flat
table with a separate folder grid; moving, renaming and deleting were one item at a time on
other pages. Phase 16 asks for uploads that continue while the user works anywhere in the
panel, survive a reload by resuming from the server's offset, and a Finder-like list (tree,
multi-select, keyboard, drag-and-drop, context menu) that stays fast with 5,000 items. The
constraints did not change: server-rendered Go templates + htmx, a strict CSP
(`script-src 'self'; style-src 'self'`, no inline anything), Uzbek first, roles enforced on
the server.

## Decisions

### 1. Navigation without page loads: `hx-boost` on `<body>`
- Signed-in pages boost every link and GET form; `<body>` stays, its content is swapped, so
  JavaScript state (the upload queue and its `tus` uploads) lives for the whole visit.
- The widget `#upload-widget` has `hx-preserve`: it is the same DOM node on every page.
- Everything client-side is either delegated from `document` or runs from `htmx.onLoad`;
  scripts load once in the layout (htmx never runs scripts in swapped content:
  `allowScriptTags:false`, and the CSP would refuse them anyway). The player is started from
  `admin.js` when a `#player` appears and stopped before a swap.
- Server side: `redirect()` answers htmx requests with `HX-Location` (target `body`) so a
  POST-redirect-GET stays boosted; the login page uses `HX-Redirect` (full load, new CSRF
  cookie). Pages rendered as the answer to a POST send `HX-Push-Url: false`. Error pages of a
  navigation replace the body like a normal load would.
- Title, sidebar state, focus (`#main`), scroll per history entry (sessionStorage) and
  back/forward are handled; `historyCacheSize: 0` (no DOM snapshots in localStorage — they
  would contain signed URLs).
- `attributesToSettle` is `class`, `width`, `height` — **not** `style`: htmx would copy the old
  element's `style` attribute with `setAttribute`, which the CSP refuses (found by the e2e).
  Inline styles are never needed; positions are set through CSSOM.

### 2. The upload manager (`uploader.js`)
- One queue per user (`localStorage` key `admin-upload-queue:v2:<admin id>`), no `File`
  objects stored (impossible); after a reload interrupted items are "waiting" and the widget
  says "N ta yuklash uzildi — davom ettirish uchun xuddi shu fayllarni tanlang".
- Re-choosing files matches waiting items by path, else by name + size + modification time;
  the widget's "choose the same files" resumes **every** waiting item of that file (it may be
  queued for two folders), a normal add only the item of the same destination.
- Resuming asks the server for a fresh upload token and the tus upload URL of the existing
  video (`POST /admin/upload/token`), then `HEAD` → `PATCH` from the server's offset; tus
  fingerprints in localStorage are not used.
- A reload can cut the create request after the server made the video but before the browser
  learned its id. The item remembers `createPending`; its next create sends `adopt=1`, and the
  server returns the video this admin created for the same folder, title and size during the
  last day whose upload never started (status `created`, creator taken from the audit log)
  instead of a 409 "duplicate of itself" and an orphan. Anything else is an ordinary create.
- Widget modes: collapsed ("3/21 · 42%" ring), expanded (per file progress, speed, ETA,
  pause/resume all, retry, cancel, open folder), minimized. Visible only while something is
  active, paused, waiting or failed; hides 4 s after everything is done. The tab title gets a
  "NN% · " prefix. `beforeunload` warns while uploads run; signing out asks first.

### 3. Upload tokens are tied to the session that issued them
Owner conditions: revoke on logout, disable, downgrade, tenant removal; keep the session alive
only while bytes move.
- Admin-issued upload tokens carry `adm` (admin id) and `iat`. The API's tus handler asks
  `UploadGrantValid` on **every** tus request: the admin exists, is active, has a live
  session, may still upload in that tenant, and `iat > upload_tokens_valid_after`. Otherwise
  401 `upload_token_revoked` (not counted as an auth failure). Without a checker it fails
  closed.
- Logout, disable, role change to a role without upload and 2FA reset set
  `upload_tokens_valid_after = now()` and cut the user's PATCH bodies that are in flight
  (`uploadactivity.Registry.Revoke` sets the read deadline), so a running chunk stops at once.
  The widget halts with "Yuklash ruxsati bekor qilindi … Qayta kiring va xuddi shu fayllarni
  tanlang" and a sign-in link; nothing is dropped silently.
- `POST /admin/session/keepalive` extends the idle timeout only if this admin's PATCH bodies
  moved bytes within the last 2 minutes (the registry records progress at most once a second).
  The endpoint itself does not count as activity; paused or stalled uploads let the session
  expire; the 12 h absolute limit is never extended.

### 4. Per-user UI preferences (`admins.ui_prefs`)
Allowlisted schema validated in Go: `view` (`list|grid|columns|gallery`), `sort`
(`name|duration|size|status|modified`), `sort_dir`, `density`, `grid_size`, and
`expanded_folders` (canonical folder UUIDs, at most 500, stored compactly). Updates are
operations (`{"expand": id}` etc.), JSON only (415 otherwise), unknown keys 400, > 16 KB 413;
the column has a `CHECK` (object, ≤ 16,384 bytes). Templates only see the typed `UIPrefs`;
raw JSON is never rendered.

### 5. The Finder list
- One tree: folders first (always), then videos, in the user's sort order. Expanded folders
  are rendered expanded on the server (≤ 2,000 rows, ≤ 20 levels), so a reload shows the same
  tree. Expanding loads the folder's rows (`GET /admin/videos/rows?folder=…&level=…`).
- Paging: 200 videos per request (`LIMIT 201` tells whether there is more); a placeholder row
  with `hx-trigger="intersect once"` loads the next page. Offset paging is fine here: the sort
  keys are user-chosen and the lists are per folder; offsets are bounded (≤ 1,000,000,
  multiples of 200).
- Markup: an ARIA `treegrid` of `div` rows laid out with CSS grid (`aria-level`,
  `aria-expanded`, `aria-selected`, roving `tabindex`), a `listbox` of cards in grid view.
- Selection: click, Shift (range), Cmd/Ctrl (toggle), Ctrl/Cmd+A. Keyboard: arrows, Home/End,
  Right/Left expand/collapse or go to child/parent, Enter opens, Space quick look (a
  `<dialog>` with the player; arrows move to the next video), F2 rename, Delete (confirmation
  dialog, focus starts on Cancel), Shift+F10 / menu key opens the menu.
- Context menu and "…" button: open, quick look, rename, move, copy embed link (a 1 h test
  link, audited), upload here, delete. Items the role cannot use are not rendered.
- Drag-and-drop: rows (editors only, `draggable` is not rendered for viewers) onto folder rows,
  the breadcrumb or the list; a folder cannot be dropped into itself or its subtree. Files
  dropped from the OS onto a folder go to the upload manager with that folder as destination.
- Bulk endpoints: `POST /admin/items/move` and `/admin/items/delete` (JSON, ≤ 1,000 items,
  CSRF header). **Every item is checked before anything changes**: same tenant, in the user's
  scope (404 otherwise, no existence oracle), no cycles (409); folder deletes are recursive.
  Rename: `POST /admin/videos/{id}/rename`, and the folder rename route answers JSON when
  asked. All of it is audited per item.
- Posters are lazy `<img>` with fixed width/height (no layout shift) and signed URLs whose
  expiry is bucketed to the hour (the same URL for an hour, so the browser cache works).
- Mobile: one tappable column (a tap opens), the "…" button always visible.

### 6. Performance with 5,000 rows (measured, `e2e/finder_e2e.py`)
- `htmx:load` fires for every inserted row (200 per page); handlers must be O(1) per row. The
  first version scanned all rows per load (O(n²)): up to 500 ms frames while pages loaded,
  now ≤ 100 ms.
- `content-visibility: auto` and `user-select: none` on rows were measured **slower** in WebKit
  (it pays for them on every scroll frame: 58 ms → 29 ms per frame without them); Chrome and
  Firefox already scroll the full DOM at 60 fps. Text selection on Shift/Ctrl clicks is
  prevented in the script instead. The "…" button is hidden with `visibility`, not `opacity`.
- Results (headless, container): Chrome and Firefox scroll 5,000 rows at p95 16.7 ms per frame;
  loading all 25 pages while scrolling never freezes (every frame < 250 ms). Playwright's Linux
  WebKit paints in software (no GPU, no async scrolling like Safari) and reaches ~30 fps
  (p95 < 40 ms); bare text rows reach 16 ms there, so the remaining cost is the rows' content.
  Windowing (rendering only visible rows) was not needed for the target and would complicate
  keyboard navigation, selection and server-rendered rows; it stays an option for Phase 17's
  gallery if needed.

## Consequences
- The panel behaves like an application, but stays server-rendered; without JavaScript every
  page still works through ordinary links and forms (the Finder degrades to links).
- Each JS module must be idempotent and delegated; new pages must not rely on inline scripts.
- Upload tokens issued by the panel are only as long-lived as the session (24 h TTL cap, and
  revoked on the events above); API-issued tokens (tenant backends) are unaffected.
- The e2e suites (`upload_manager_e2e.py`, `finder_e2e.py`, `folder_upload_e2e.py`) run in
  Chrome, Firefox and WebKit against an isolated stack (`e2e/run_admin_stack.sh`).
