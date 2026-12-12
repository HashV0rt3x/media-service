# v3 preview — Phase 17 design gate

Grid and Gallery views on the Videos page in the refreshed style, taken for
owner approval before the rest of Phase 17 (Columns view, hover-scrub sprites,
density, keyboard view shortcuts) is built.

How they were taken:

```sh
SEED_SQL=e2e/v3_preview_seed.sql SEED_CMD='python3 e2e/preview_media.py' \
SHOTS=e2e/v3_preview_shots.py e2e/run_admin_stack.sh
```

The seed is synthetic: five folders (one empty), twelve top-level videos in
every state, subtitle languages on some. `preview_media.py` draws gradient
posters and encodes short real HLS for the ready videos so the gallery player
plays. Desktop is 1440×900, mobile 390×844. Unprefixed files are Chromium.

| File | What it shows |
|---|---|
| `grid-desktop-{light,dark}-hover.png` | Grid (size M): folder mosaics, video cards with duration, state chips, language chips; a second-row card hovered |
| `grid-desktop-{light,dark}-menu.png` | Card "⋯" menu open |
| `grid-desktop-{light,dark}-scrolled.png` | Scrolled grid: sticky glass topbar over content |
| `grid-s-desktop-light.png`, `grid-xl-desktop-light.png` | Size slider at S and XL |
| `grid-folder-desktop-light.png` | Inside a folder in grid view |
| `grid-mobile-{light,dark}[-scrolled].png` | Grid on a phone |
| `gallery-desktop-{light,dark}.png` | Gallery: stage player + info panel, filmstrip below |
| `gallery-processing-desktop-{light,dark}.png` | Gallery with a processing video selected (no player yet) |
| `gallery-folder-desktop-{light,dark}.png` | Gallery with a folder selected (mosaic + "Open folder") |
| `gallery-mobile-{light,dark}[-strip].png` | Gallery on a phone; `-strip` is scrolled to the filmstrip |
| `firefox-gallery-desktop-light.png` | Gallery in Firefox |
| `webkit-gallery-mobile-light.png`, `webkit-grid-desktop-light-hover.png` | WebKit rendering |

Known artifact: headless Chromium draws its native loading ring over the
gallery player even while HLS plays; Firefox and WebKit do not.
