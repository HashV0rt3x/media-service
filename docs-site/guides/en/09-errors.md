# Errors, limits, pagination {#errors}

## Native API errors

```json
{"error": {"code": "not_found", "message": "video not found", "request_id": "…"}}
```

| Status | `code` | Meaning |
|---|---|---|
| 400 | `invalid_argument`, `invalid_body`, `invalid_subtitle`, `invalid_url`, `invalid_event` | bad request |
| 401 | `unauthorized` | missing or wrong key |
| 403 | `quota_exceeded` | the company's storage is full |
| 404 | `not_found` | not found (or another company's) |
| 409 | `invalid_state`, `not_ready`, `upload_started`, `legacy_audio`, `limit_reached` | not possible in the current state |
| 413 | `too_large` | file too large |
| 429 | `rate_limited` | too many requests (wait `Retry-After`) |
| 500 | `internal` | internal error (send us the `request_id`) |

## Kinescope-compatible errors

```json
{"error": {"code": 400404, "message": "not found"}}
```

Main codes: `100101` (no header), `100102` (wrong token), `100103` (no permission), `400400` (validation error, with `invalid_params`), `400404` (not found), `400216` (bad sort field), `409322` (the video is being replaced), `501501` (out of scope).

## Rate limits

Defaults (your company may have other values): 20 requests per second per API key (bursts up to 40), 50 per second for playback tokens. Above that: `429` with a `Retry-After` header.

## Pagination and sorting

- Native API: `GET /v1/videos?limit=25` → `next_cursor` in the answer; next page: `?cursor=<next_cursor>`.
- Kinescope-compatible: `page` (from 1), `per_page` (up to 100); `meta.pagination.total` in the answer. Privacy domains use `offset`/`limit`.
- Sorting: `order=created_at.desc,title.asc` (lower-case direction).

## Video statuses

@@lifecycle@@

`partial: true` — the video already plays; higher qualities are being added.

## FAQ

**How long until a video is ready?** The first quality is usually ready within a fraction of the video's duration; wait for `video.partial_ready`.

**Can viewers download a video?** Links are signed and short-lived and the video is split into segments; screen recording cannot be prevented, but the watermark identifies who leaked it.

**How do I keep the API key safe?** Keep it on your server only, never give it to the browser, rotate it from time to time.

**Do the Kinescope SDKs work?** The IFrame API and iframe links work. Kinescope's npm packages load their own script URL; if they cannot be pointed at ours, use the IFrame API directly.

## Changelog

- **2026-12-02** — 1.0: native API reference, Kinescope-compatible API (VOD), token-less player mode, this page.
