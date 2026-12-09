# Kinescope-compatible API — interface contract (VOD core)

Status: draft 1, written 2026-12-01 from the public Kinescope documentation only (no account,
no traffic captures, no Kinescope code). Every statement carries a source tag; the tags are
listed below. Anything the docs do not state is marked **unknown — verify with a real account**.
The doc pages themselves say some values were "not verified by calls"; those are marked
**doc-unverified**.

This file is the source of truth for `kinescope-compat.yaml` (OpenAPI) and for the contract tests.
If the implementation and this file disagree, the implementation is wrong — or this file is
updated first, with a source.

## Sources

| Tag | URL |
|-----|-----|
| GR | https://docs.kinescope.com/developer-guides/api-general-rules/ |
| AU | https://docs.kinescope.com/api/getting-started/authentication/ |
| ER | https://docs.kinescope.com/api/getting-started/errors/ |
| UP | https://docs.kinescope.com/developer-guides/file-upload-via-api/ |
| TU | https://docs.kinescope.com/developer-guides/tus-protocol-implementation/ |
| VC | https://docs.kinescope.com/api/video/core/ (`#v1-videos`, `#v2-videos`) |
| EN | https://docs.kinescope.com/api/video/enrichment/ |
| PJ | https://docs.kinescope.com/api/workspace/projects/ (`#v1-projects`, `#v1-folders`) |
| PR | https://docs.kinescope.com/api/player-delivery/protection/ (`#v1-privacy-domains`) |
| IN | https://docs.kinescope.com/api/integrations/ (`#v1-webhooks`, `#v1-access-tokens`) |
| WT | https://docs.kinescope.com/developer-guides/webhook-types/ |
| SE | https://docs.kinescope.com/player-docs/embedding/simple-iframe-embed/ |
| IA | https://docs.kinescope.com/player-docs/embedding/iframe-api/ |
| IC | https://docs.kinescope.com/player-docs/embedding/iframe-api-create-player/ |
| IP | https://docs.kinescope.com/player-docs/embedding/iframe-api-control-player/ |
| AC | https://docs.kinescope.com/player-docs/embedding/iframe-api-auto-connect/ |
| WC | https://docs.kinescope.com/player-docs/embedding/web-components/ |
| LB | https://docs.kinescope.com/player-docs/libraries/ |

No machine-readable OpenAPI/Swagger spec was found on docs.kinescope.com (checked `/api/`); our
`kinescope-compat.yaml` is therefore written by hand from this file.

---

## 1. Hosts

| Role | Kinescope host | Our setting | Source |
|------|----------------|-------------|--------|
| REST API | `https://api.kinescope.io` (`/v1/...`) | `COMPAT_API_HOST` | GR, VC |
| Uploader | `https://uploader.kinescope.io` (`/v2/init`, `/v2/video`, `/v2/poster`) | `COMPAT_UPLOADER_HOST` | UP, VC, EN |
| Upload endpoint (returned by `/v2/init`) | regional, e.g. `https://eu-ams-uploader-1.kinescope.io/v2/upload/<uuid>`; clients must use it exactly as returned | `COMPAT_UPLOADER_HOST` + `/v2/upload/<uuid>` | UP, VC |
| Embed / play links, poster/preview URLs | `https://kinescope.io/embed/<id>`, `https://kinescope.io/<id>`, `/<id>/poster.{jpg,webp}`, `/<id>/poster/{xs,sm,md,lg}.{jpg,webp}`, `/<id>/preview` | `COMPAT_PLAYER_HOST` | SE, IC, UP |
| IFrame API script | `https://player.kinescope.io/latest/iframe.player.js` (`?auto` for auto-connect) | `COMPAT_PLAYER_SCRIPT_HOST` (defaults to `COMPAT_PLAYER_HOST`) | IA, AC |
| Web component script | `https://player.kinescope.io/latest/elements/kinescope-iframe-player.js` | out of scope (see §12) | WC |

API version: GR names only v1 as "stable"; the API index also has v2 for upload, posters and live.

## 2. Authentication

- Header: `Authorization: Bearer <token>` on every API and uploader call. [GR]
- Token format: **UUID** ("must be in UUID format"). Each token belongs to one workspace; the
  workspace is derived from the token, there is no workspace header. [GR]
- Exception: `GET /v1/dictionaries/timezones` needs no token. [AU] (out of scope)
- Upload step 2 (`POST`/`PATCH`/`HEAD` on the returned endpoint) sends **no token**; the endpoint
  URL itself is the permission. [VC]
- Token scopes (from the access-token API): `scope.api.permissions` ⊂ {`read`, `write`, `delete`},
  `scope.upload.permissions` or `scope.upload.entities[] {id, permissions}`. [IN] Which endpoint
  needs which permission: **unknown — verify with a real account**.

| Situation | HTTP | `error.code` | Source |
|-----------|------|--------------|--------|
| No `Authorization` header | 400 (no `WWW-Authenticate`) | 100101 | ER |
| Token invalid / revoked / expired | 401 | 100102 | ER |
| Token lacks permission for resource | 403 | 100103 | ER |

## 3. Envelopes

Single object [GR]:
```json
{"data": { ... }}
```
List [GR]:
```json
{"meta": {"pagination": {"page": 1, "per_page": 10, "total": 156},
          "order": {"created_at": "desc"}},
 "data": [ ... ]}
```
- `page`, `per_page`, `total`: integers. `order`: object `field → "asc"|"desc"`. No `has_more`.
- Exception — privacy domains, players and access tokens use offset style [PR, IN]:
  `{"meta": {"offset": 0, "limit": 10, "total": 22, "total_count": 0, "order": {"created_at": "asc"}, "parent_id": null}, "data": [...]}`.

Delete success [VC, EN, IN]: `{"data": {"success": true}}` with HTTP 200. Exception: folder delete
returns the deleted folder object in `data` [PJ].

Error [ER]:
```json
{"error": {"code": 400400, "message": "...", "detail": "...",
           "invalid_params": [{"index": 0, "name": "title", "reason": "required", "message": "..."}]}}
```
- `code` (number): stable, does not repeat the HTTP status (e.g. 400404 with HTTP 404). Clients
  branch on `code`, never on `message`.
- `message` (string): not stable. `detail` (string, optional). `invalid_params` (array, optional):
  `index` (number), `name`, `reason` (`required`, `oneof`, `notempty_if`, `not exists`, `exists`,
  `date_in_the_past`, `datetime`, `excluded_with`, …), `message`. GR's example omits `index`.
- 5xx: `path` and `timestamp` (RFC 3339 UTC) instead of `detail`. [ER]
- `X-Request-ID` response header on success and on 400/401/500; not on 404/405. [GR, ER]

### Error codes in scope [ER, VC]

| code | HTTP | meaning |
|------|------|---------|
| 1 | 400 | empty body ("io error") |
| 100101 / 100102 / 100103 | 400 / 401 / 403 | auth (§2) |
| 100106 | unknown — verify | limit reached |
| 400101 | 400 | JSON syntax error |
| 400102 | 400 | JSON type error |
| 400216 | 400 | `order` field not allowed (also case-wrong direction such as `title.DESC`) |
| 400236 | 400 | referenced folder does not exist (`invalid_params`) |
| 400301 | 400 | identifier not parseable (accepted forms: UUID with dashes, UUID without dashes, base58) |
| 400302 | 400 | 21–22 char identifier with a non-base58 character (`O`, `I`, `l`) |
| 400400 | 400 | validation error / missing required query param |
| 400404 | 404 | object missing or not visible to this token (the common one) |
| 400405 | 405 | method not allowed |
| 404404 | 404 | listed (`NO_SUCH_ENTITY`), shown in the Cut-video table; GET examples use 400404. We return **400404** everywhere. |
| 409322 | 409 | video already being edited/replaced |
| 500500 | 500 | internal error |

HTTP statuses listed by GR: 200, 201, 204, 400, 401, 402, 403, 404, 405, 409, 413, 422, 429, 500.
Status code for `429` responses (body `error.code`): **unknown — verify with a real account**.

**Our extensions (not in Kinescope docs):** endpoints that exist in Kinescope but are out of scope
for us return HTTP **501** with `{"error": {"code": 501501, "message": "not supported by this
Kinescope-compatible API: <feature>"}}`. Unknown paths return 404 / 400404. Other codes of ours:
409409 (conflict: non-empty project/folder delete, default project delete, poster not ready,
video not ready), 413413 (JSON body over 1 MB), 429429 (rate limited; `Retry-After` is set).

## 4. Pagination, ordering, limits, retries

- `page` (int, default 1, starts at 1), `per_page` (int, default 10; max "depends on endpoint
  (usually up to 100)"). [GR] We use max 100 everywhere.
- `page=0` produces 500500 on Kinescope [ER]. **We deviate**: 400 / 400400.
- `order=field.dir[,field2.dir]`, `dir` ∈ `asc`/`desc` (case-sensitive); missing direction = asc;
  unknown field → 400216. [GR, ER] Allowed fields per endpoint: **unknown — verify**; we allow
  `created_at`, `updated_at`, `title` (videos) / `name` (projects, folders).
- Rate limits published: 10 req/s, 300 req/min, request size 10 MB; ER says these were not
  observed in practice and no `RateLimit-*`/`Retry-After` headers are sent. [GR, ER] We keep our
  own per-tenant limits and **do** send `Retry-After` on 429.
- No `Idempotency-Key`; a retried POST creates a second object. [ER, VC]

## 5. Identifiers

- Object IDs are UUIDs in most examples. Some examples use 22-character base58 strings
  (e.g. folder IDs, `project_id` in Move video). [PJ, VC] ER code 400301 says the API accepts
  "UUID with dashes, UUID without dashes, or base58". Our reading: base58 is another encoding of
  the same 128-bit UUID — **inferred, verify with a real account**. We accept all three forms on
  input and always output dashed UUIDs, unless the object was imported with a different stored form.
- `short_id` (integer, e.g. `199511990`) appears in the Update-video response only [VC];
  `play_link`/`embed_link` examples use both numeric (`https://kinescope.io/199511994`) and
  22-char IDs. The importer stores every such form as an alias.

## 6. Projects and folders [PJ]

### Project object
| field | type | notes |
|-------|------|-------|
| `id` | string (UUID) | |
| `name` | string | |
| `privacy_type` | string | observed `anywhere`, `nowhere`, `custom`; full enum unknown — verify |
| `privacy_domains` | []string | domain names, not IDs |
| `privacy_email_domains` | array | always `[]` in examples; we return `[]` |
| `privacy_share` | object | always `{}`; we return `{}` |
| `player_id` | UUID | we return `null` (players out of scope) — verify clients tolerate it |
| `favorite` | bool | we return `false` |
| `size` | number | unit unknown; we return total source bytes — verify |
| `items_count` | number | |
| `encrypted` | bool | always `false` (DRM out of scope) |
| `folders` | []Folder | |
| `created_at` / `updated_at` | datetime / datetime\|null | RFC 3339 with microseconds |

| Method | Path | Body | Response |
|--------|------|------|----------|
| POST | `/v1/projects` | `name` (req), `privacy_type` (req), `privacy_domains` (req), `player_id`, `encrypted`, `catalog_type` (`vod`\|`live`) | `{"data": Project}`; status code unknown — verify (we use 200) |
| GET | `/v1/projects` | query `page`, `per_page`, `catalog_type`; order default `name.asc` | list envelope |
| GET | `/v1/projects/:project_id` | | `{"data": Project}`; 404 → 400404 |
| PUT | `/v1/projects/:project_id` | partial: `name`, `privacy_type`, `privacy_domains`, `apply_to_videos` (bool, undocumented meaning — we apply privacy to all videos in the project when true), `player_id` | `{"data": Project}` |
| DELETE | `/v1/projects/:project_id` | | status/body unknown — verify; we return 200 `{"data":{"success":true}}` |

`catalog_type=live` and `encrypted=true` → 501501.

### Folder object
`id`, `name`, `project_id`, `parent_id` (UUID; root representation — null or project id — unknown,
verify; we return `null` for folders directly in a project and accept either form on input),
`size`, `items_count` (both over the folder and its sub-folders), `created_at`, `updated_at`,
`deleted_at` (null). Nesting depth unknown; ours is at most 20 levels (`folder.MaxDepth`).

**Default project (D1):** every tenant has a virtual project named "Default"
(id = UUIDv5 of the tenant id) holding the videos and folders outside every project. It is listed
first-class in `GET /v1/projects`; it cannot be renamed, restricted (400400) or deleted (409409).

| Method | Path | Body | Response |
|--------|------|------|----------|
| POST | `/v1/projects/:project_id/folders` | `name`, `parent_id` | 200 `{"data": Folder}` |
| GET | `/v1/projects/:project_id/folders` | `page`, `per_page`, `order` (default `created_at.desc`) | list envelope |
| GET | `/v1/projects/:project_id/folders/:folder_id` | | `{"data": Folder}` / 400404 |
| PUT | `/v1/projects/:project_id/folders/:folder_id` | `name` | `{"data": Folder}` |
| DELETE | `/v1/projects/:project_id/folders/:folder_id` | | 200 `{"data": Folder}` (the deleted folder — documented exception) |

What happens to videos inside a deleted project/folder: **unknown — verify**. We refuse with 409
if the project/folder is not empty (data-loss safety; documented deviation).

## 7. Videos [VC]

### Video object
| field | type | our mapping |
|-------|------|-------------|
| `id` | string | video UUID |
| `project_id` | string | project of the video's folder chain |
| `folder_id` | string\|null | null when directly in project |
| `version` | number | starts at 0, +1 on replace |
| `title`, `subtitle`, `description` | string | `subtitle` stored, not shown in our UI |
| `status` | enum `pending`, `uploading`, `pre-processing`, `processing`, `aborted`, `done`, `error` | see §7.1 |
| `progress` | number 0–100 | see §7.1 |
| `duration` | number (seconds, float) | `duration_seconds` |
| `assets` | []Asset | see below |
| `has_audio` | bool | |
| `audio_tracks` | []{`id`, `language`, `label`, `file_size`, `filetype`, `original_name`, `download_link`} — omitted when none | our audio tracks; `filetype` = `"aac"`, `original_name` = label, `download_link` = "" |
| `chapters` | {`items`: [{`time`, `title`}], `enabled`, `show_on_load`} | always `{"items":[],"enabled":false,"show_on_load":false}` (chapters out of scope) |
| `privacy_type` | `anywhere`\|`nowhere`\|`custom` | §10 |
| `privacy_domains` | []string | §10 |
| `privacy_email_domains`, `privacy_share` | `[]`, `{}` | constants |
| `poster` | Poster\|null | active poster |
| `additional_materials` | [] | always `[]` |
| `additional_materials_enabled`, `annotation_text_enabled`, `annotation_video_enabled` | bool | `false` |
| `play_link` | string | `https://<COMPAT_PLAYER_HOST>/<id>` |
| `embed_link` | string | `https://<COMPAT_PLAYER_HOST>/embed/<id>` |
| `hls_link` | string | depends on the tenant setting `compat_stable_hls_link` (§7.2); Kinescope's link is long-lived |
| `subtitles` | []Subtitle | §8 |
| `subtitles_enabled` | bool | true when any subtitle exists |
| `tags` | []string | stored, round-tripped |
| `player_id` | UUID\|null | null |
| `created_at`, `updated_at`, `deleted_at` | datetime | |
| `chat_preview`, `chat_inside_player`, `chat_expand_on_load`, `meta` (live) | — | omitted (live/chat out of scope) — verify clients tolerate it |
| `workspace_id`, `storage_id`, `short_id` | — | `short_id` only for imported videos that had one; others omitted |

The Get-video and Update-video examples show different field sets [VC]; we always return the
full Get-video shape.

Asset (from examples; no table in the docs): `id`, `video_id`, `original_name`, `file_size`,
`md5` (original only), `filetype`, `quality` (`original`, `1080p`, `720p`, `480p`, `360p`),
`resolution` (`"WxH"`), `url`, `download_link`, `created_at`, `updated_at`, `deleted_at`.
We list one asset per ready HLS rendition (`quality` = rendition name, `filetype` = `"hls"`,
`url` = "", `download_link` = ""). The source file is never offered for download (it is not
exposed by nginx). Whether clients need `download_link`: **unknown — verify** (Kinescope's
example has "" on renditions).

### 7.1 Status mapping (ours → Kinescope)

| our status | Kinescope `status` | `progress` |
|------------|--------------------|-----------|
| `created` | `pending` | 0 |
| `uploading` | `uploading` | upload % |
| `uploaded` | `pre-processing` | 0 |
| `processing` | `processing` | renditions done / planned × 100 |
| `ready`, `partial=true` | `done` (playable); `processing` when the tenant setting `compat_strict_done` is on | renditions done / planned × 100 (< 100) |
| `ready` | `done` | 100 |
| `failed` | `error` | 0 |
| upload expired / cancelled | `aborted` | 0 |

Terminal statuses: `done`, `error`, `aborted`; `progress` is not a readiness signal. [VC]
`suspended` exists only in the webhook list [WT]; we never send it.

`compat_strict_done` (per tenant, default **off**):
- off — "fast publish": `done` as soon as the first quality plays; `progress` < 100 until every
  quality is ready. `media.update.status` with `done` is sent once, at that moment.
- on — `processing` until every quality is ready, then `done` (closest to Kinescope's behaviour
  for first uploads; slower to publish). `done` is sent once, when the last quality is ready.

### 7.2 `hls_link`

`compat_stable_hls_link` (per tenant, default **off**):
- off — `hls_link` is a freshly signed, short-lived URL to the master playlist (our default
  security rule). A client that stores it will see it expire; it must re-read the video.
- on — `hls_link` is `https://<COMPAT_PLAYER_HOST>/<video_id>/master.m3u8`, a stable URL. Every
  request answers `302` to a freshly signed short-lived master playlist URL
  (`Cache-Control: no-store`). Checks on that request: the video exists, is playable and not
  `nowhere`; when the request carries `Origin` or `Referer`, its host must be allowed by the
  privacy rules of §10 (requests with neither are allowed, as native apps send neither);
  per-IP and per-video rate limits (429 with `Retry-After`); every redirect is logged with
  request ID, video, tenant, client IP and referer host. Trade-off: anyone who has the stable
  link can play the video for as long as it exists — the same exposure as Kinescope's own
  long-lived link, and weaker than our signed links (see ADR 0013).

### Endpoints
| Method | Path | Request | Response |
|--------|------|---------|----------|
| GET | `/v1/videos` | `page`, `per_page`, `order` (`created_at.desc,title.asc` form), `project_id`, `folder_id` (undocumented here — verify), `status[]`, `video_ids[]`, `q` | list envelope; `meta.order` echoes the order |
| GET | `/v1/videos/:video_id` | | `{"data": Video}` / 400404 |
| PATCH | `/v1/videos/:video_id` | partial: `title`, `description`, `privacy_type`, `privacy_domains`, `additional_materials_enabled`, `tags` (in example, not in the list) | `{"data": Video}` |
| PUT | `/v1/videos/:video_id/move` | `project_id`, `folder_id` | **unknown — verify**; we return 200 `{"data": Video}` |
| DELETE | `/v1/videos/:video_id` | | 200 `{"data":{"success":true}}` (permanent) |

`q` matching rules: **unknown — verify**; we do case-insensitive substring on title.
`status[]` values: the status enum.

Out of scope → 501501: `POST /v1/videos/:id/copy`, `/cut`, `/concat`, `PUT /v1/videos/:id/chapters`,
`/v1/videos/:id/unique-codes*`, `/v1/videos/:id/annotations*`, `/v1/additional-materials*`.

## 8. Subtitles [EN]

Subtitle object: `id`, `video_id`, `description` (the only label field), `language` (e.g. `ru`),
`file` (string, "" in all examples), `file_name` (e.g. `<uuid>.vtt`, may be null), `hls_file` (""),
`url` (signed URL to the .vtt). Auto-generated tracks also carry `status`, `position`, `data`,
`active`, `updated_at`.

| Method | Path | Request | Response |
|--------|------|---------|----------|
| POST | `/v1/videos/:video_id/subtitles` | `multipart/form-data`: `language`, `description`, `file` (VTT or SRT) | 200 `{"data": Subtitle}` |
| GET | `/v1/videos/:video_id/subtitles` | "paginated" per prose; only example is `{"data": null}` | we return `{"data": [Subtitle...]}` without `meta` — **verify** (`null` vs `[]` when empty: we return `[]`) |
| GET | `/v1/videos/:video_id/subtitles/:subtitle_id` | | `{"data": Subtitle}` |
| PATCH | `/v1/videos/:video_id/subtitles/:subtitle_id` | `language`, `description` | `{"data": Subtitle}` |
| PATCH | `/v1/videos/:video_id/subtitles/reorder` | bare JSON array of subtitle UUIDs (full list) | example shows one object — ambiguous; we return the reordered list — **verify** |
| DELETE | `/v1/videos/:video_id/subtitles/:subtitle_id` | | 200 `{"data":{"success":true}}` |

`url` is a short-lived signed link to the whole track as one WebVTT file (`subs/<dir>/all.vtt`,
written when the track is published); `file_name` is `<id>.vtt`. `description` maps to our label
(1–64 characters, unique per video). Languages are ISO 639-1 codes in lower case.

Out of scope → 501501: `POST .../subtitles/auto` (speech recognition), `POST .../subtitles/:id/copy`.
Mapping: our `subtitle_tracks` (Phase 13): `description` ↔ label, our sanitiser and encoding
detection apply unchanged.

## 9. Posters [EN, UP]

Poster object: `id`, `type` (`image`), `from_time`, `to_time` (numbers), `status` (`done`; other
values unknown — verify; ours: `processing`, `done`, `error`), `active` (bool), `original`, `md`,
`sm`, `xs` (image URLs). We produce one size, so the four URLs are the same short-lived signed
link (empty until `done`). A frame poster is rendered by the worker from the best rendition (one
HLS segment, never the source); a time beyond the duration is rejected (400400).

| Method | Host | Path | Request | Response |
|--------|------|------|---------|----------|
| POST | API | `/v1/videos/:video_id/posters` | JSON `from_time` (seconds, float) — frame grab | **unknown — verify**; we return 200 `{"data": Poster}` with `status: "processing"` until the frame is extracted |
| GET | API | `/v1/videos/:video_id/posters` | page/per_page | list envelope, order `created_at.desc` |
| GET | API | `/v1/videos/:video_id/posters/:poster_id` | | `{"data": Poster}` / 400404 |
| POST | API | `/v1/videos/:video_id/posters/:poster_id/active` | no body | **unknown — verify**; we return 200 `{"data": Poster}` |
| DELETE | API | `/v1/videos/:video_id/posters/:poster_id` | | we return 200 `{"data":{"success":true}}` |
| POST | uploader | `/v2/poster` | headers `X-Video-ID`, `X-Poster-URL` (documented for live events) | **unknown — verify**; we accept it for VOD videos and fetch the URL through the SSRF-safe fetcher (§11.4) |

Uploading a poster image as a request body: **not documented** — we do not invent one.
Public poster URLs on the player host: `/<id>/poster.{jpg,webp}`, `/<id>/poster/{xs,sm,md,lg}.{jpg,webp}`. [UP]

## 10. Privacy [PR, PJ, VC]

- Projects and videos carry `privacy_type` (`anywhere` | `nowhere` | `custom`) and
  `privacy_domains` ([]string, used when `custom`).
- Workspace domain list: privacy-domain object `id`, `workspace_id`, `domain` (wildcards like
  `*.example.com` allowed), `created_by_user_name`, `created_at`, `updated_at`, `archived_at`,
  `media_count`.

| Method | Path | Request | Response |
|--------|------|---------|----------|
| POST | `/v1/privacy-domains` | `domain` | `{"data": PrivacyDomain}` (status unknown — we use 200); `created_by_user_name` = `api token <token id>` |
| GET | `/v1/privacy-domains` | offset style | offset envelope (§3) |
| PUT | `/v1/privacy-domains/:domain_id` | `domain`, `archived` (bool → `archived_at`) | `{"data": PrivacyDomain}` (unknown — verify) |
| DELETE | `/v1/privacy-domains/:domain_id` | | 200 `{"data":{"success":true}}` (unknown — verify) |

**How we enforce it** — see §12.4 (decisions D7/D8). The workspace privacy-domain list maps to
the tenant's allowed domains (used for pages opened with our signed token); a video's or
project's own `privacy_type` / `privacy_domains` decide token-less playback.

DRM (`/v1/drm/*`) → 501501.

## 11. Upload [UP, TU, VC]

### 11.1 Two-step (init + send)
`POST https://<uploader>/v2/init`, `Content-Type: application/json`, Bearer token.

| body field | type | notes |
|------------|------|-------|
| `type` | `video` \| `attachment` \| `replace` | required; `attachment` → 501501; `replace` fields undocumented — we accept `video_id` and treat it like `X-Replace-Video-ID` — **verify** |
| `parent_id` | UUID | project or folder; required for `video` |
| `title` | string | required for `video` |
| `filesize` | int (bytes) | required for tus |
| `filename`, `description`, `subtitle` | string | |
| `client_ip` | string | accepted, ignored (single region) |
| `preview` | {`start`, `length`, `quality`} | → 501501 if present |

Response: `{"data": {"id": "<uuid>", "endpoint": "https://<uploader>/v2/upload/<uuid>"}}`.
Status: VC says 200, TU says 201 — **conflict, verify**; we return 200. `data.id` is the video id;
the endpoint id is a separate random id (the capability), valid 24 h and for one upload.
With `filesize`, the video goes to `uploading` at once and the endpoint accepts tus; without it,
only one plain POST (sized by `Content-Length`) is possible.

Step 2 on `endpoint`, **no token** [VC]:
- plain `POST` with the raw file as body (not resumable), or
- tus: `HEAD` → `Upload-Offset`, `PATCH` from that offset → `204 No Content` with the new
  `Upload-Offset`. [TU, VC] `Tus-Resumable` version is not documented; we speak tus 1.0.0
  (tusd v2). Chunk size and maximum file size: not documented; ours are per-tenant limits.
- Endpoint lifetime: **unknown — verify**; ours is 24 h, single video, unguessable 122-bit ID.
  Expired, finished or unknown endpoints answer 404. tus errors from the tus server (409 offset
  ahead of the stored one, 413) have a plain-text body (Kinescope's format is not documented). A
  PATCH behind the stored offset (a re-sent chunk) is continued from the stored offset (ADR 0015).

### 11.2 Single request
`POST https://<uploader>/v2/video`, raw body (an older doc version described multipart — doc-unverified):

| header | notes |
|--------|-------|
| `X-Parent-ID` | UUID, required (project or folder) |
| `X-Video-Title` | required |
| `X-Video-Description` | optional |
| `X-File-Name` | optional |
| `X-Video-URL` | import from URL, empty body; direct links only — YouTube links → 501501 |
| `X-Replace-Video-ID` | replace the file of an existing video |
| `X-Video-Trim` | JSON `{"start", "length"}` → 501501 if present |
| `Content-Type` | e.g. `video/mp4` |

Response 200: `{"data": {"id", "project_id", "title", "status" ("uploading"), "progress" (0), "play_link"}}`. [VC]
Ours: after a body upload the status is already `pre-processing` (the file is complete); with
`X-Video-URL` it is `pending` until the download starts (a background job downloads the file
through the SSRF-safe fetcher, then the usual pipeline runs; failures end in `error` with the
reason). Header values are taken as sent (UTF-8).

### 11.3 Replace semantics [UP, VC]
ID, links, player and stats stay; chapters/subtitles/annotations untouched; status stays `done`
and the old version plays while the new one processes; title always overwritten; description only
if non-empty; `version` +1. A second replace while one runs → 409 / 409322.

Ours: the new file is encoded into `v<N>/<rendition>/` (never over files players may have cached);
when every quality is ready the video switches in one transaction (renditions, master playlist,
duration; subtitles re-cut to the new duration; uploaded posters kept), the old directories are
removed after the track grace period, and `media.update.status` `done` is sent; a failed
replacement sends `error` with the reason and the old version keeps playing. Limits (documented
differences): the replaced version carries its audio inside the video renditions, and a video
with separately uploaded audio languages cannot be replaced (409409) — they would not match the
new file. Only a `done` video can be replaced. A replace upload that never arrives stops blocking
new ones after 24 h.

### 11.4 Our security on upload
Per-tenant max size and max duration, `ffprobe` validation, and for `X-Video-URL` / `X-Poster-URL`
an SSRF-safe fetcher (https/http only, public IPs only after DNS resolution, no redirects to
private ranges, size and time limits).

## 12. Embed and player [SE, IA, IC, IP, AC, WC, LB]

### 12.1 URLs
- `https://<player-host>/embed/<id>` (iframe src) and `https://<player-host>/<id>` (play link,
  also the `url` option of `create()`). `<id>` may also be a playlist ID [SE] — playlists out of scope.
- Recommended iframe attributes per SE: `allow="autoplay; fullscreen; picture-in-picture;
  encrypted-media; gyroscope; accelerometer; clipboard-write; screen-wake-lock;"`.

### 12.2 Query parameters [SE]
Booleans accept `true|false|1|0`; a bare `?name` means true.

| param | type | we support |
|-------|------|-----------|
| `autofocus`, `autoplay`, `autopause`, `muted`, `loop`, `playsinline`, `preload`, `background`, `transparent`, `title`, `controls`, `keyboard`, `speedbtn` | bool | yes |
| `t` | seconds | yes (start position, not a cut) |
| `seek`, `duration` | seconds | yes (fragment: timeline starts at `seek`, ends after `duration`; cut at segment boundaries) |
| `quality` | `auto` or height (`720`, `1080`) | yes |
| `audiotrack` | language (experimental) | yes (Phase 13 tracks) |
| `texttrack` | bool or language | yes |
| `no_poster` | `1\|0` | yes |
| `watermark` | string | yes, only when the tenant has watermarking on (same rule as SE) |
| `enableIframeApi` | flag [AC] | yes |
| `dnt` | bool | yes (we skip our playback metrics) |
| `externalid` | string | accepted, recorded with our metrics |
| `notifications` | bool | accepted, ignored |
| `drmauthtoken`, `adtagurl` | string | ignored (DRM/ads out of scope) |

### 12.3 IFrame API
- Script `<script-host>/latest/iframe.player.js`; global callback
  `window.onKinescopeIframeAPIReady(playerFactory)` declared before the script loads. [IA]
  The callback name is an interface identifier; it appears only in JS, never in our UI.
- Factory: `create(elementId, options) → Promise<Player>` (returns the existing instance for the
  same ID; a `<div>` is replaced by an iframe, an `<iframe>` is reused), `Events` (`Created`),
  `on`, `once`, `off`. [IA, IC]
- `create` options [IC]: `url` (required), `size {width, height}`, `behavior {preload, localStorage,
  keyboard, fullscreenFallback, playsInline, loop, autoPlay, autoPause, muted, playbackRate,
  textTrack, playlist}`, `ui {language, controls, mainPlayButton, playbackRateButton,
  playbackRates, watermark {text, mode, scale, displayTimeout}}`, `theme {subtitles, watermark,
  colors.primary}`, `settings {externalId}`, `playlist`. The type marks `playlist` required, the
  example omits it — we treat it as optional. Playlist items: out of scope (ignored).
- Player methods [IP] — all return Promises: `play`, `pause`, `stop`, `seekTo(sec)`, `isPaused`,
  `isEnded`, `getCurrentTime`, `getDuration`, `getPlaybackRate`, `setPlaybackRate`, `mute`,
  `unmute`, `isMuted`, `getVolume`, `setVolume(0..1)`, `getVideoQualityList`, `getVideoQuality`,
  `setVideoQuality`, `enableTextTrack(lang)`, `disableTextTrack`, `isFullscreen`,
  `setFullscreen(bool)`, `isPip`, `setPip(bool)`, `getPlaylistItem`, `switchTo`, `next`,
  `previous`, `setPlaylistItemOptions`, `setOptions({ui:{watermark}})`, `destroy`, plus
  `on/once/off` and `Events`. We implement all; playlist methods resolve as no-ops for a single
  video; `closeCTA` resolves as a no-op.
- Events [IP] (`{type, data, target}`): `Loaded {currentTime, duration, quality, audioTrack}`,
  `CurrentTrackChanged {item}`, `SizeChanged {width, height}`, `QualityChanged {quality}`, `Play`,
  `Playing`, `Pause`, `Ended`, `TimeUpdate {currentTime, percent}`, `Waiting`,
  `Progress {bufferedTime}`, `DurationChange {duration}`, `VolumeChange {volume, muted}`,
  `PlaybackRateChange {playbackRate}`, `Seeked`, `SeekChapter {position}`,
  `FullscreenChange {isFullscreen, type}`, `PipChange {isPip}`, `Error {error}`, `Destroy`.
  Experimental `CallAction`, `CallBookmark`, `AdBreakStateChanged`, `ControlBarVisibilityChanged`:
  never emitted. Order: `create → Loaded → Play → Playing → TimeUpdate* → Pause/Ended → Destroy`.
- Auto-connect [AC]: script loaded with `?auto` + iframes with `?enableIframeApi` → factory
  `Created` event per player.
- The `postMessage` protocol between script and iframe is **not documented** [IA..AC]; ours is our
  own design (versioned, origin-checked). Consequence: a page must load **our** script — Kinescope's
  script will not drive our iframe and vice versa.
- Fragments (`seek`/`duration`): playback starts at `seek`, stops after `duration`, seeking is
  kept inside the fragment; the timeline of the controls still shows the whole video (Kinescope
  cuts the HLS playlist so it starts at 0:00) — documented difference.
- Web component `<kinescope-iframe-player>` [WC] is marked experimental by Kinescope → out of
  scope for Phase 14.
- npm packages [LB] (`@kinescope/react-kinescope-player`, `vue-…`, `angular-…`,
  `player-iframe-api-loader`, `react-native-kinescope-video`): they load Kinescope's script from
  Kinescope's host; whether their script URL is configurable is **unknown — verify**. Not part of
  our compatibility promise in Phase 14.

### 12.4 Who may watch (decisions D7, D8)

Kinescope's `embed_link` and `play_link` carry no token. We serve them token-less only for
tenants whose platform administrator turned on **`compat_tokenless_embed`** (default off,
audited). The rules for `/embed/<id>` and `/<id>`:

| switch | video privacy (video, else project) | direct (address bar, link) | iframe on a listed domain | iframe elsewhere |
|--------|------------------------------------|----------------------------|---------------------------|------------------|
| off | any | 403 | 403 | 403 |
| on | `anywhere` | plays | plays | plays |
| on | `custom` + domains | 403 | plays | 403 |
| on | `nowhere` / `custom` without domains | 403 | 403 | 403 |

A page opened with our signed `?token=` follows the native rules in every case (tenant allowed
domains, viewer watermark). "Iframe on a listed domain" means: `Sec-Fetch-Dest` is `iframe` (or
absent), the `Referer` host matches a privacy domain (`a.uz`, `a.uz:8443`, `*.a.uz`), and the
browser enforces `frame-ancestors` with the same list. Consequence: customer pages must send a
Referer (no `Referrer-Policy: no-referrer`). Media URLs inside the page are always signed and
short-lived. Without a token there is no viewer identity: the moving watermark shows the
tenant's name (or the documented `watermark` parameter) and the tenant's burned-in logo stays —
**a token-less view cannot be traced to a viewer**. No QoE beacons are sent for token-less
views. Posters (`/<id>/poster…`) redirect to the signed active poster only for token-less tenants;
the stable `hls_link` (§7.2) is independent of this switch.

## 13. Webhooks [IN, WT]

Webhook object: `id`, `name`, `endpoint`, `login`, `password` (always `"<REDACTED>"` in responses),
`events` ([]string), `created_at`, `updated_at`, `deleted_at`.

| Method | Path | Body | Response |
|--------|------|------|----------|
| POST | `/v1/webhooks` | `name`, `endpoint`, `login`, `password`, `events` | 200 (doc shows "200 OK · 201 Created" — verify; we use 200) `{"data": Webhook}` |
| GET | `/v1/webhooks` | page/per_page | list envelope, `meta.order {"name": ...}` |
| PUT | `/v1/webhooks/:webhook_id` | same fields | `{"data": Webhook}` |
| DELETE | `/v1/webhooks/:webhook_id` | | 200 `{"data":{"success":true}}` |

No GET-by-ID is documented; we add none.

Delivery: `POST`, JSON body, HTTP Basic auth with `login`/`password` when set; deliveries are not
signed; order not guaranteed; no delivery ID. [IN, WT] Success: IN says any 2xx, WT says 200 —
we accept any 2xx. Retries (IN, marked unverified by the site itself): 10 s timeout, ~15 s
interval, up to 50 attempts. We use our existing retry policy (documented in docs/webhooks.md).

Payload (`media.update.status`, the only in-scope event):
```json
{"event": "media.update.status", "data": {"id": "<video uuid>", "status": "<status enum>", "message": "<only on error>"}}
```
Our additions, which do not change the payload: the same headers as our native webhooks
(docs/webhooks.md) — `X-Webhook-ID`, `X-Webhook-Event`, `X-Webhook-Delivery`,
`X-Webhook-Timestamp`, `X-Signature: sha256=…` (HMAC-SHA256 with a per-webhook secret over
`timestamp + "." + raw_body`). The secret is returned once, in an extra `secret` field of the
create response (our extension). Other 12 events
(`live.*`, `speak.*`) → creating a webhook with them returns 400400 with `invalid_params`
reason `oneof`.

## 14. Out of scope (501501)

live events/restreams (`/v2/live*`, `/v1/live*`), Speak (`/v1/speak*`), DRM (`/v1/drm*`),
analytics (`/v1/analytics*`), billing (`/v1/billing*`), CDN zones, unique codes, annotations,
additional materials, playlists, players (`/v1/players*`), tags endpoints, chapters, copy/cut/concat,
auto subtitles, `/v1/access-tokens*` (tokens are issued with `mediactl`/admin), `X-Video-Trim`,
`preview`, YouTube import.

## 15. Deliberate differences from Kinescope

| # | Area | Kinescope (docs) | Us |
|---|------|------------------|----|
| 1 | `page=0` | 500500 | 400 / 400400 |
| 2 | 404 code | 400404 and 404404 both appear | always 400404 |
| 3 | Out-of-scope endpoints | exist | 501 / 501501 (our code) |
| 4 | `hls_link` | long-lived | short-lived signed (default) or stable redirect URL (`compat_stable_hls_link`), §7.2 |
| 5 | Fast publish | `done` when processed | `done` when first quality plays (default) or strict (`compat_strict_done`), §7.1 |
| 6 | Delete non-empty project/folder | not documented | 409, nothing deleted |
| 7 | Token-less playback | always (embed/play links have no token) | only with the tenant switch `compat_tokenless_embed` (D7), rules of §12.4 (D8) |
| 8 | Rate limits | published 10 req/s, no `Retry-After` | per-tenant limits, `Retry-After` on 429 |
| 9 | Webhooks | unsigned, Basic auth | Basic auth **plus** our signature headers; payload unchanged |
| 10 | IFrame API | Kinescope script and protocol | our own script and protocol, same public JS interface |
| 11 | `chapters`, `additional_materials`, players, tags endpoints, live fields | supported | constant empty values / 501 |
| 12 | Upload endpoint | regional host, lifetime unknown | `COMPAT_UPLOADER_HOST`, 24 h |
| 13 | `X-Video-URL` | any URL incl. YouTube | public direct links only (SSRF-safe); YouTube → 501 |
| 14 | Access tokens | `/v1/access-tokens` API | issued with `mediactl`/admin; API → 501 |
| 15 | Replace | any video | only a `done` video; refused when it has uploaded audio languages; new version has muxed audio |
| 16 | `X-Video-URL` status | `uploading` | `pending` until the download job starts |
| 17 | Watermark without a token | viewer data is optional in Kinescope too | tenant name/logo only: a token-less view cannot be traced to a viewer |
| 18 | Domain-restricted videos | — | never playable directly; customer pages must send a Referer |
| 19 | Fragments | playlist cut, timeline from 0:00 | playback limited to the fragment, timeline shows the whole video |
| 20 | Poster sizes / WebP | xs/sm/md/lg, JPEG and WebP | one JPEG size behind every name (302) |
| 21 | IFrame API | Kinescope's script and protocol | our script (`/latest/iframe.player.js`) with the same public interface; `setPip` is refused, playlists are a single item |

## 16. Open items — verify with a real account (owner)

1. Required permission per endpoint for `read`/`write`/`delete` scopes.
2. Status codes for create/delete where the docs are silent (projects, posters, privacy domains,
   move, `/v2/init` 200 vs 201).
3. Whether base58 IDs are encodings of the same UUIDs; folder `parent_id` for root folders.
4. `GET /v1/videos` `folder_id` filter, `q` semantics, allowed `order` fields.
5. Subtitles list shape (`data: null` vs `[]`, pagination), reorder response.
6. Webhook retry policy and which status codes count as success.
7. Whether the npm player packages accept a custom script URL.
8. `download_link` availability for the original file (decides what the importer can copy).
