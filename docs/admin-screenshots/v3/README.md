# v3 — Phase 17: four views, hover-preview frames, refreshed style

The Videos page after Phase 17. Taken with the synthetic preview seed (folders, videos in every
state, posters, real short HLS and 20-frame sprite sheets for the ready videos):

```sh
SEED_SQL=e2e/v3_preview_seed.sql SEED_CMD='python3 e2e/preview_media.py' \
  e2e/run_admin_stack.sh e2e/v3_preview_shots.py
```

The same run checks text contrast in every view and theme, the hover frames and leaving a page
with a player. Desktop is 1440×900, phone 390×844. Unprefixed files are Chromium;
`firefox-*` and `webkit-*` are the same scenes in those browsers.
`docs/admin-screenshots/v3-preview/` keeps the design-gate screenshots as approved.

| File | What it shows |
|---|---|
| `grid-desktop-{light,dark}-hover.png` | Grid (size M): folder mosaics, cards with duration, state and language chips; a card hovered |
| `grid-desktop-{light,dark}-scrub-hover.png` | Hover-preview frames: the pointer over a poster shows the frame at that position, with a progress line |
| `grid-desktop-{light,dark}-menu.png` | A card's context menu (glass) |
| `grid-desktop-{light,dark}-scrolled.png` | Scrolled grid under the solid top bar |
| `grid-{s,xl}-desktop-light.png`, `grid-folder-desktop-light.png` | Card sizes S and XL; inside a folder |
| `grid-mobile-{light,dark}[-scrolled].png` | Grid on a phone |
| `columns-desktop-{light,dark}.png` | Columns: a folder opened in the second column, a video's preview on the right |
| `columns-mobile-{light,dark}.png` | Columns on a phone (one column per screen, swiped) |
| `gallery-desktop-{light,dark}.png` | Gallery: player stage, details, filmstrip |
| `gallery-folder-desktop-{light,dark}.png`, `gallery-processing-desktop-{light,dark}.png` | Gallery with a folder, with a video still processing |
| `gallery-mobile-{light,dark}[-strip].png` | Gallery on a phone |
| `list-compact-desktop-light.png` | The list in compact density |
