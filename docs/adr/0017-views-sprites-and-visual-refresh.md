# ADR 0017 — Four views, hover-preview frames and the visual refresh

- Status: accepted
- Date: 2026-12-12
- Phase: 17 (`feat/views-refresh`)

## Context
Phase 16 gave the Videos page a Finder-style list (tree, multi-select, keyboard, drag-and-drop,
200-item pages, 5,000 items smooth). Phase 17 adds three more ways to look at the same items —
a poster grid, a Finder-like column browser and a gallery with a player — plus frames that follow
the pointer across a poster, a compact density, and a visual refresh with "glass" on floating
layers. The owner approved the Grid and Gallery design at the gate (screenshots in
`docs/admin-screenshots/v3-preview/`) and decided: plain 1–4 as view shortcuts while the list has
focus; measure the glass top bar's scroll cost in WebKit and drop its blur if it is not smooth.
Constraints unchanged: Go templates + htmx (hx-boost), strict CSP (`script-src 'self'`,
`style-src 'self'`; CSSOM changes are allowed, inline `style` attributes are not), roles checked
on the server, Uzbek first.

## Decisions

### 1. One list engine for four views
- Every view renders the same rows (`finder-rows`) in its own markup; `#finder` is the list being
  worked in, and selection, keyboard, menu, rename/move/delete, drag-and-drop, OS file drops and
  role checks are the Phase 16 code, unchanged in behaviour.
- **Columns** reuse the existing endpoints: a folder's column is `GET /admin/videos/rows?folder=…&level=1`
  (rendered as column items when the user's view is `columns`), a video's preview is
  `GET /admin/videos/{id}/quicklook?panel=column`. No new endpoint, so no new permission surface.
- Each column is its own `listbox`; the active one carries `id="finder"` (moved on pointerdown
  and focus). The columns left of it keep their single selection: the path. The path is kept per
  tab in `sessionStorage` and reopened after a reload, a move or the back button.
- Dragging an unselected item in a column moves just it and leaves the selection alone —
  selecting it would close the columns to the right, i.e. the drop targets. A column right of a
  dragged folder shows what is inside it, so it refuses the drop in the UI too (the server
  already answers 409 `err.folder_cycle`).
- A search stays a flat list in every view (columns need one tenant and a folder to browse).

### 2. Shortcuts 1–4 (owner decision)
- `1` list, `2` grid, `3` columns, `4` gallery — plain digits, only while focus is in the list,
  grid or a column; never in an input, select, textarea or contenteditable, never with
  Cmd/Ctrl/Alt/Shift (Cmd/Ctrl+1..4 switch browser tabs). The view buttons' tooltips end in
  "(1)"…"(4)", the keyboard hint line says "1–4 ko'rinish". Focus returns to the same item in
  the new view (the first item when it is not shown there, e.g. a child of an expanded folder).
- No `aria-keyshortcuts` on the buttons: the shortcut only works with focus in the list, and the
  attribute would announce it as global.

### 3. Density
- `density: compact | comfortable` (already in the Phase 16 `ui_prefs` allowlist) applies to the
  list and the columns; the toggle sits in the toolbar and switches at once (no reload). The grid
  has its S/M/L/XL card size instead.

### 4. Hover-preview frames ("sprites")
- **Worker job `sprites`** (River, transcode queue, priority 4 — behind every transcode, one live
  job per video version): reads the *smallest ready rendition* from storage (init + segments
  concatenated into one fMP4), so it works for new videos and for the backfill alike and never
  needs the source. ffmpeg decodes key frames only (`-skip_frame nokey`, `fps=1/interval`):
  up to 100 frames, at least 2 s apart, 160×90 letterboxed; Go tiles them (stdlib
  `image/jpeg`, 10 per row) into `sprite.jpg` and writes `thumbs.vtt` (one cue per tile,
  `#xywh=` fragments).
- **Storage** `videos/<id>/sprites/<version>/` — versioned like replaced renditions, so caches
  never serve frames of an old file; the old version's directory goes to track garbage with its
  renditions. nginx: the `/hls/` allowlist gains `sprites/<N>/(sprite.jpg|thumbs.vtt)`
  (`immutable` caching is right because the path is versioned).
- **DB** (migration 00014): `videos.sprite_version`, `videos.sprite_count` (both or neither).
  Frames count only when `sprite_version = version`; the UI asks for nothing else.
- **When**: enqueued in the same transaction that makes a video fully ready
  (`video.Service.transitionTx`) and that switches a replacement in (`tracks.FinishReplace`).
  A job for a version the video no longer has does nothing. Frames are optional: failures are
  logged, never change the video's state.
- **Backfill**: `mediactl sprites backfill [--tenant ID] [--batch 500] [--dry-run]` queues every
  ready video without current frames, in id order. Interrupting and re-running is safe: done
  videos no longer match and a waiting job for the same version is not queued twice.
- **UI**: a card carries `data-sprite` (signed, short-lived, same URL scheme as its poster) and
  `data-sprite-n`. On pointer move (mouse/pen; touch has no hover) the tile under the pointer's
  x-position is shown through CSSOM `background-position` on an overlay, with a progress bar;
  the sheet loads on the first hover, the poster shows until it is there.
- **Not done: frames over the player's seek bar.** The embed player uses the browser's native
  controls, whose seek bar a page cannot draw on. `thumbs.vtt` is written so a custom control bar
  can use it. Building one changes the public embed for every tenant, so the owner moved it to a
  future phase of its own (2026-12-12; ROADMAP, "Kelajakdagi bosqichlar").

### 5. Glass only where it does not cost smoothness
- Backdrop blur only on floating layers (menus, dialogs, the upload widget), with a solid
  fallback without `backdrop-filter` and under `prefers-reduced-transparency: reduce`.
- **The sticky top bar is solid, on its own compositing layer** (`will-change: transform`; it has
  no fixed-position children, so nothing changes for them).
- Measured with `e2e/scroll_perf.py`: the 5,000-video folder fully loaded, list and grid scrolled
  120 px per frame, variants switched in place with CSSOM, passes of all variants alternating in
  rotated order, 3×300 frames per variant. Frame time p50/p95, and frames over 50 ms out of 900
  (measured before the card fixes in §6, which brought Firefox's grid to 17.1/17.1 ms):

  | Browser, view | shipped: solid, own layer | glass (the design-gate top bar) | solid, no own layer |
  |---|---|---|---|
  | WebKit, list | 29/33 ms, 0 | 30/34 ms, 0 | 26/31 ms, 2 |
  | WebKit, grid | **54/63 ms, 616** | 54/63 ms, 578 | 68/83 ms, 892 |
  | Firefox, list | 17.1/17.1 ms, 0 | 17.1/17.1 ms, 0 | 17.1/17.1 ms, 0 |
  | Firefox, grid | **17.1/33.2 ms, 6** | 17.1/50.3 ms, **119** | 17.1/33.2 ms, 10 |
  | Chrome, list and grid | 16.7/16.8 ms, 0 | 16.7/16.8 ms, 0 | 16.7/16.8 ms, 0 |

- What the numbers say:
  - WebKit (the browser the owner asked about) is under a smooth 60 fps in the grid with any
    top bar. Its first A/B run compared the glass bar with a solid bar *without* its own layer
    (list: 249 of 1,200 frames over 50 ms vs 43). The later runs separate the two causes: the
    win came from the bar being its own layer, not from dropping the blur. A glass bar is a layer
    by itself, so in WebKit glass and the shipped bar cost the same.
  - In Firefox, the blur itself is the cost. With it, 13 % of grid frames take three refreshes
    (p95 50 ms); without it the grid holds 60 fps but for 6 frames in 900.
  - Chrome is unaffected.
- Decision: no blur on the top bar (Firefox), and the solid bar gets its own layer (WebKit grid
  p95 83 → 63 ms). A glass top bar would be no faster in WebKit than this and is janky in Firefox.
  Playwright's Linux WebKit paints in software without a GPU; real Safari composites on the GPU
  and should do far better. These are relative numbers from one machine (same session, same
  data), not Safari's.
- The upload widget keeps its glass. Shown over the scrolling grid it costs nothing measurable:
  WebKit 54/66 ms with glass vs 54/65 ms solid, Firefox 17.1/33.2 vs 17.1/33.2, Chrome 16.7 both.
  (One earlier run measured a 259 ms p95 with the widget's glass, from a single 1.5 s stall; it
  did not repeat.)

### 6. 5,000 items stay smooth in every view
- **Hover while scrolling.** A pointer resting over the grid while the page scrolls puts a new
  card under it every frame, and each card starts its hover (lift, shadow). In WebKit that
  tripled the frame time (p50 151 ms vs 55 ms with the pointer away). While the page scrolls a
  transparent **scroll shield** covers the results, so hover does not change until the scroll
  settles (150 ms). Inside a column, a sticky shield in the column does the same (a shield
  outside it would take the wheel away from the column).
- **The shield comes down only on a frame that saw no scroll.** The first version hid it from a
  150 ms timer reset by every scroll event. In WebKit a single frame over 150 ms let the timer
  fire between two scroll frames; the shield dropped, the cards under the pointer went back into
  hover, the next frame was slower still, and the page stayed in that loop: 600-frame passes at
  p50 250–400 ms, starting at a random point and never recovering (pointer away: 41–47 ms).
  The idle check now runs in `requestAnimationFrame`, after that frame's scroll events, and
  re-arms while scrolling continues: three fresh-page passes with the pointer over the cards,
  p50 per 100 frames 43–51 ms throughout.
- **Firefox: two paint costs on the cards.** The 5,000-card grid held 60 fps but for one frame
  in twenty (p95 33 ms). Probing one property at a time (`e2e/_probe_ff.py`, not kept):
  - the placeholder icon was faded with `opacity: .55` on an SVG, which Firefox paints as a
    group per icon; a translucent colour looks the same — pointer away: p95 33 → 17.1 ms;
  - with the pointer over the cards, any resting `box-shadow` on them (also a 1 px shadow without
    blur) kept p95 at 33 ms; without it 17.1 ms. The cards lost their resting shadow (6 % black
    in light, 30 % in dark, 1–2 px under the card); the border outlines them, hover and
    selection keep their shadows.
- Rejected on measurement (these runs predate the shield idle fix above, so the slower
  numbers may include that loop; the alternatives lost for the reasons given either way):
  - switching `pointer-events` off on the list: every variant (class on `<html>`, class on
    the list, inline style) restyles all 5,000 items once per scroll start — 170 ms in Chrome,
    400 ms in WebKit;
  - a `position: fixed` shield: a viewport-sized fixed layer makes Playwright's software-painted
    WebKit repaint the whole page per frame (grid 105/123 ms); an absolute shield inside
    `#results` scrolls with the content (64/75 ms);
  - one capturing `scroll` listener on `document` for all columns: with it WebKit's window
    scrolling became four times slower (grid 262/313 ms); each column gets its own listener.
- Columns get an opaque background, and rows stay cheap to paint (no shadows or transitions).
- Results (`e2e/views_e2e.py`, pointer resting over the items, 600 frames, p50/p95):

  | | Chrome | Firefox | WebKit |
  |---|---|---|---|
  | grid, 5,000 cards | 16.7/16.8 ms | 17.1/17.1 ms | 36/44 ms |
  | a column, 5,000 items | 16.7/16.8 ms | 17.1/17.1 ms | 16/17 ms |

  Playwright's Linux WebKit paints in software (no GPU, no asynchronous scrolling as in Safari);
  its Phase 16 grid measured 49/60 ms on the same machine the same day, so its grid limit is
  p95 < 70 ms; Chrome and Firefox are held to p95 < 20 ms (60 fps).

### 7. Found on the way: OS file drops lost files in WebKit
- WebKit rejects `FileSystemFileEntry.file()` with `NotFoundError` for a dropped file that has no
  path on disk; `uploadDrop.entries` swallowed the error and the drop did nothing. Top-level
  files now come from `DataTransferItem.getAsFile()` (read during the event); only directories
  are walked. The Phase 16 Finder e2e had skipped this check in WebKit on a wrong assumption
  ("not scriptable"); it runs there now.

## Consequences
- One more worker job per video (seconds: key frames of the smallest rendition) and ~100–250 KB
  per video version on disk.
- Deploying needs the nginx template change, the migration, and one `mediactl sprites backfill`.
- The columns path lives in `sessionStorage` (per tab, never sent to the server).

## Alternatives considered
- Frames from the source during transcoding: cheaper by one read, but no backfill for videos
  whose source is gone, and replacements would need a second code path.
- WebP sheets: smaller, but not every ffmpeg build in our images has libwebp; JPEG is universal.
- A WebVTT-driven scrub in the UI: one more request per card; the frame count in the row is
  enough to compute the tile.
