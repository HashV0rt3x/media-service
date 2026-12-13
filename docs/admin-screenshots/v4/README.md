# v4 — Phase 19: the admin panel in the "Oqim" design

Every page of the admin panel after Phase 19, to compare with the mockups in `design/oqim/`
(ADR 0019). Chrome 158, Firefox 159 and WebKit 27.2 (Playwright 1.65.2); desktop 1440×920, the
mockups' size (the video page 1440×1180, like its mockup), and phone 390×844 at 2x; light and
dark (the sign-in pages are always dark). Example data from `e2e/v4_seed.sql`: the tenant "Demo
akademiya", example names, domains and addresses, and real short HLS for the ready videos.

## In git: eight key scenes
Chrome, desktop, light (the sign-in page is always dark), WebP at quality 90:
- [`chrome-signin-desktop.webp`](chrome-signin-desktop.webp) — `signin`
- [`chrome-overview-desktop-light.webp`](chrome-overview-desktop-light.webp) — `overview`
- [`chrome-videos-grid-desktop-light.webp`](chrome-videos-grid-desktop-light.webp) — `videos-grid`
- [`chrome-videos-list-desktop-light.webp`](chrome-videos-list-desktop-light.webp) — `videos-list`
- [`chrome-video-desktop-light.webp`](chrome-video-desktop-light.webp) — `video`
- [`chrome-upload-queue-desktop-light.webp`](chrome-upload-queue-desktop-light.webp) — `upload-queue`
- [`chrome-users-desktop-light.webp`](chrome-users-desktop-light.webp) — `users`
- [`chrome-account-desktop-light.webp`](chrome-account-desktop-light.webp) — `account`

## The full set: a CI artifact
Every scene below in the three browsers, desktop and phone, light and dark — 300 PNG files named
`<browser>-<scene>-<device>[-<scheme>].png`, about 78 MB — is not kept in git: each redesign
would add it to the history again. The `admin-shots` workflow
(`.github/workflows/admin-shots.yml`) makes the set for every pull request that changes the admin
panel, and on demand, and uploads it as the run's `admin-screenshots-v4` artifact (kept 90 days).
Locally, one isolated stack per browser (the seed names the tenant as in the mockups):

```sh
make e2e-shots                  # PNG in ~/.cache/media-e2e-shots/v4
make e2e-shots BROWSERS=webkit  # one browser
```

## Scenes

| Scene | Mockup board (`design/oqim/`) | What it shows |
|---|---|---|
| `signin` | "Kirish + 2FA", variant A (`LoginGlass.dc.html`) | Sign-in: the brand above the glass card, the language switch below |
| `signin-2fa` | the same, second step | The 2FA step with four digits typed into the six boxes |
| `overview` | "Umumiy koʻrinish" (`Overview.dc.html`) | Stat cards, status bars (in place of the views chart), queue and failures, recent activity |
| `overview-platform` | — | The same for a platform admin: every tenant, a tenants card, Grafana links |
| `videos-grid` | "Videolar — panjara" (`Admin.dc.html`) | The root folder in the grid: folder mosaics, cards in every state |
| `videos-list` | "Videolar — Finder roʻyxati" (`VideosList.dc.html`) | The same folder as the Finder list |
| `videos-columns` | — (Phase 16) | Columns: the course open, a lesson's preview on the right |
| `videos-gallery` | — (Phase 17) | Gallery: a ready video on the stage (desktop), the strip |
| `videos-menu` | — (Phase 16) | A card's "…" menu (desktop) |
| `quicklook` | — (Phase 16) | Space on a search result in the list: the quick look (desktop) |
| `sidebar-collapsed` | the sidebar (`Sidebar.dc.html`) at 76 px | The overview with the collapsed sidebar (desktop) |
| `drawer` | the sidebar on a phone | The phone drawer open |
| `video` | "Video sahifasi — til va subtitrlar" (`VideoDetail.dc.html`) | The video page, tab Umumiy: player, details, renditions, transcode job, ffprobe |
| `video-tracks` | the same board | Tab "Til va subtitrlar": audio languages (none) and two subtitle tracks |
| `video-embed` | the same board, Embed tab | Tab Embed: a one-hour embed test link just made |
| `upload` | "Yuklash" (`Upload.dc.html`) | The upload page, empty: drop zone, "Qayerga", the sidecar card |
| `upload-queue` | the same board, with its queue | Three short lessons uploaded, a note skipped (not a video), a 20 MB video still on its way |
| `upload-widget` | the widget in "Videolar — panjara" | The upload widget, expanded over the Videos page |
| `users` | "Foydalanuvchilar" (`Users.dc.html`) | People with roles, 2FA, a blocked user and an open invite; role cards; invite form |
| `user` | — | One person (the editor with 2FA) |
| `apikeys` | "API kalitlar" (`ApiKeys.dc.html`) | Keys and a compatibility token in one table, a revoked key; allowed embed sites |
| `webhooks` | "Webhookʻlar" (`Webhooks.dc.html`) | Endpoint cards: working, failing, and a disabled one in the compatibility format with Basic auth |
| `webhook` | — | One endpoint (the failing one) and its deliveries |
| `audit` | "Audit jurnali" (`Audit.dc.html`) | Filters, quick periods, a few days of entries with one failed sign-in |
| `account` | "Akkaunt" (`Account.dc.html`) | Profile, language and theme (moved here from the top bar), 2FA, password, session |
| `tenants`, `tenant` | — | Platform admin: tenants with their domains; one tenant's page |
| `not-found` | — | The 404 page inside the panel |

## Checks (every shot)
No sideways scroll; every image on screen loaded; every control has an accessible name; WCAG AA
contrast for every text on screen, its colour composited through the translucent layers down to
the page, with each background glow's colour counted as a possible background (the worst one
decides); no console errors. Chrome also measures the layout shift of four cold page loads
(sign-in, overview, Videos, Users) while the web fonts arrive. The run on 2026-12-13 passed every
check: Chrome 405, Firefox 401, WebKit 401. About 4,530 texts were measured per browser; the
lowest is 4.67:1 (white on the lighter stop of the primary button's gradient). The layout shift
was 0 on each load.

## Differences from the mockups
Decided with the plan (ADR 0019):
- No top bar on desktop; language and theme are on the Account page. Logout is at the bottom of
  the sidebar.
- The dark theme is ours: there is no dark mockup.
- No blur on the upload widget, the context menus or anything that scrolls; the sidebar is
  solid navy (the mockup's translucent one gives its muted labels 3.8:1 on the light page).
- Status chips without counts; the wordmark in lower case; no "Maʼlumotlar Oʻzbekistonda
  saqlanadi" line on the sign-in page.
- Colours changed for WCAG AA: the primary button gradient, links, control borders, the focus
  ring, the sign-in card's links and field borders, and the video page's active tab (ADR 0019 §4).
- What the mockups show but the backend does not have is left out: view statistics (the overview
  chart, the "Statistika" tab), transcode percentages, failure reasons on cards, the audit tenant
  filter, invite e-mails, webhook success rates and response times, and the rest of ROADMAP
  19-bosqich "Keyinga qoldirilgan ishlar". The overview shows status bars instead of the chart.
- The video page has no "Embed havolasini nusxalash" button in its header (the Embed tab is right
  below); webhooks have no "+ Endpoint" button (endpoints come from the API), and their
  deliveries are on each endpoint's page (`webhook`), not in one "Soʻnggi yetkazishlar" table
  under the cards (that needs a new query: a follow-up).

Seen in the shots, not design changes:
- The context menu opens to the left of its "…" button (as since Phase 16).
- The upload widget floats over the page's bottom right corner and covers what is there.
- Date fields show the browser's own format (`mm/dd/yyyy` for Playwright's locale).
- The widget reads "kutilmoqda…" (waiting) until it has measured a speed.
- The source file is "mavjud emas" (not available): the seed has no source files.
- The platform admin is the stack's `e2e@example.com`.
