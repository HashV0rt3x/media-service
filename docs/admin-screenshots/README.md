# Admin panel screenshots

- `v4/` — Phase 19, the "Oqim" design: eight key scenes (Chrome, desktop, light, WebP; the
  sign-in page is always dark). The full set — every page in Chrome, Firefox and WebKit, desktop
  1440×920 (the video page 1440×1180) and phone 390×844, light and dark — is not in git: it is
  the `admin-screenshots-v4` artifact of the `admin-shots` CI workflow, or `make e2e-shots`
  locally. `v4/README.md` names the mockup board of each scene and the differences from the
  mockups.
- `v3/` — the Videos page after Phase 17 (four views, hover-preview frames, refreshed style),
  Chrome, Firefox and WebKit, desktop and phone, light and dark; see `v3/README.md`.
  `v3-preview/` — the Phase 17 design gate (Grid and Gallery) as approved on 2026-12-12.
- `v2/` — the Phase 12 design (palette B), every page on desktop (1440×900) and mobile
  (390×844 @2x), light and dark: `{desktop,mobile}-{light,dark}-<page>.png`. Pages: overview,
  videos (flat list and folder browsing), folder, nested folder, folder delete confirmation, video,
  upload (with a queue), tenants, tenant, users, user, API keys, webhooks, webhook, audit, account,
  404, login, invite, 2FA step. Role views: `desktop-*-tenant-admin-*.png`,
  `desktop-*-viewer-*.png`. Also the mobile drawer, collapsed sidebar, English UI, the
  duplicate-name dialog and the video page with a generated test link
  (`*-video-test-link.png`). Phase 13: the "Til va subtitrlar" tab (`*-video-tracks.png`, an old
  muxed video `*-video-tracks-legacy.png`, a subtitle parse error `*-video-tracks-error.png`, the
  viewer's read-only view `desktop-*-viewer-video-tracks.png`), a 2-language video with its
  player (`*-video-multilang.png`) and the preview's audio menu (`*-video-audio-menu.png`).
  Made by `e2e/admin_shots.py` (`MULTILANG_VIDEO` = a video with several languages).
- `v2/e2e/` — folder upload in Chrome, Firefox and WebKit (`e2e/folder_upload_e2e.py`): queue with
  the interrupted upload, the queue after a reload waiting for the files, the duplicate prompt and
  the resulting folder. `test-links-{chrome,firefox,webkit}.png`: the "Test links" box after
  copying an embed URL (`e2e/test_links_e2e.py`). Phase 13: `player-audio-menu-*.png`,
  `player-subtitles-uz-*.png` (cue above the watermark), `player-iphone-fullscreen-subtitles-webkit.png`
  (`e2e/multilang_e2e.py`); `sidecar-queue-*.png`, `sidecar-queue-done-*.png`,
  `sidecar-tracks-tab-*.png` (`e2e/sidecar_upload_e2e.py`).
- `v2/phase16/` — Phase 16 in Chrome, Firefox and WebKit. `finder-<browser>-{desktop,mobile}-{light,dark}.png`:
  the Finder list (5,000-video folder, an expanded folder, a selection); `*-mobile-*-menu.png`
  the "…" menu on a phone; `*-grid-desktop-light.png` the grid view; `*-quicklook.png` quick
  look (`e2e/finder_e2e.py` with `e2e/finder_seed.sql`). `upw-<browser>-expanded.png`: the
  upload widget while navigating; `upw-*-interrupted.png`: after a reload ("N ta yuklash
  uzildi"); `upw-*-revoked.png`: after signing out in another tab (`e2e/upload_manager_e2e.py`).
  `v2/e2e/folder-view-*` and `upload-*` were retaken with the Phase 16 UI.
- `*.png` in this folder — the Phase 10 design (superseded), kept as Phase 10 evidence.
