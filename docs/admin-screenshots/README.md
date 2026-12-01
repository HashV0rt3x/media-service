# Admin panel screenshots

- `v2/` — current design (Phase 12, palette B), every page on desktop (1440×900) and mobile
  (390×844 @2x), light and dark: `{desktop,mobile}-{light,dark}-<page>.png`. Pages: overview,
  videos (flat list and folder browsing), folder, nested folder, folder delete confirmation, video,
  upload (with a queue), tenants, tenant, users, user, API keys, webhooks, webhook, audit, account,
  404, login, invite, 2FA step. Role views: `desktop-*-tenant-admin-*.png`,
  `desktop-*-viewer-*.png`. Also the mobile drawer, collapsed sidebar, English UI, the
  duplicate-name dialog and the video page with a generated test link
  (`*-video-test-link.png`). Made by `e2e/admin_shots.py`.
- `v2/e2e/` — folder upload in Chrome, Firefox and WebKit (`e2e/folder_upload_e2e.py`): queue with
  the interrupted upload, the queue after a reload waiting for the files, the duplicate prompt and
  the resulting folder. `test-links-{chrome,firefox,webkit}.png`: the "Test links" box after
  copying an embed URL (`e2e/test_links_e2e.py`).
- `*.png` in this folder — the Phase 10 design (superseded), kept as Phase 10 evidence.
