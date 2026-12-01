# Webhooks

media-service notifies your backend when a video changes state.

## Events

| type | when |
|------|------|
| `video.partial_ready` | the first (360p) rendition is playable — you may open the lesson already |
| `video.ready` | all renditions are done |
| `video.failed` | the upload was invalid or transcoding failed (`failure_reason` explains) |
| `video.deleted` | the video was deleted |
| `video.tracks_updated` | an audio language or subtitle track was added, changed, replaced, removed, finished encoding or failed (`data.tracks` holds the current lists; see `docs/tracks.md`) |
| `webhook.test` | sent by `POST /v1/webhooks/{id}/test` |

`video.tracks_updated` carries the track lists next to the video:

```json
{"type":"video.tracks_updated","data":{"video":{"id":"…","status":"ready"},
 "tracks":{"audio":[{"id":"…","language":"uz","language_name":"Oʻzbekcha","label":"Oʻzbekcha","source":"stream",
                     "status":"ready","default":true}],
           "subtitles":[{"id":"…","language":"ru","language_name":"Русский","label":"Русский","source":"upload",
                         "default":false,"forced":false,"offset_ms":0,"cues":412,"published":true}]}}}
```

## Register an endpoint

```http
POST /v1/webhooks
Authorization: Bearer msk_…
Content-Type: application/json

{"url": "https://lms.example.com/hooks/media", "events": ["video.ready", "video.partial_ready", "video.failed"]}
```

The response contains `secret` (`whsec_…`) **once** — store it; it is kept encrypted on our side
and cannot be shown again (delete and re-create the endpoint to rotate). Omitting `events`
subscribes to all video events. URLs must be `https://` and resolve to public addresses;
redirects are not followed. At most 10 endpoints per tenant.

Other calls: `GET /v1/webhooks`, `DELETE /v1/webhooks/{id}`,
`GET /v1/webhooks/{id}/deliveries` (last 100 deliveries with status, attempts, last HTTP
status/error), `POST /v1/webhooks/{id}/test`.

## Request format

```http
POST /hooks/media HTTP/1.1
Content-Type: application/json
User-Agent: media-service-webhooks/1.0
X-Webhook-ID: 7b1c…            (event id — same for every retry; use it to dedupe)
X-Webhook-Event: video.ready
X-Webhook-Delivery: 2f0e…      (delivery id)
X-Webhook-Timestamp: 1796035247
X-Signature: sha256=5d41402abc4b2a76b9719d911017c592…

{"id":"7b1c…","type":"video.ready","created_at":"2026-11-30T10:21:08Z","tenant_id":"…",
 "data":{"video":{"id":"…","title":"Lesson 1","status":"ready","partial":false,
 "duration_seconds":600.1,"width":1920,"height":1080,"has_poster":true,"ready_at":"…"}}}
```

## Verifying the signature

`X-Signature = "sha256=" + hex(HMAC_SHA256(secret, X-Webhook-Timestamp + "." + raw_body))`

1. Use the **raw** request body (before JSON parsing).
2. Compare in constant time.
3. Reject timestamps more than 5 minutes from your clock (replay protection).
4. Answer `2xx` quickly (within 10 s); do slow work asynchronously.
5. Deliveries are **at least once**: dedupe on `X-Webhook-ID`.
6. Order is **not guaranteed** (retries can reorder `video.partial_ready` and `video.ready`).
   Use `data.video.status`/`partial` and `created_at`, or simply re-read
   `GET /v1/videos/{id}`, instead of assuming order. The body's key order/whitespace may differ
   from the examples — always verify the raw bytes.

### Go (tested — `examples/webhook-receiver`, and `webhook.Verify` in this repo)

```go
func verify(secret, signature, timestamp string, body []byte) bool {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)).Abs() > 5*time.Minute {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(timestamp + "."))
	m.Write(body)
	return hmac.Equal([]byte(signature), []byte("sha256="+hex.EncodeToString(m.Sum(nil))))
}
```

### Python (tested against payloads signed by this service's Go signer)

```python
import hashlib, hmac, time

def verify(secret: str, signature: str, timestamp: str, body: bytes) -> bool:
    try:
        ts = int(timestamp)
    except (TypeError, ValueError):
        return False
    if abs(time.time() - ts) > 300:
        return False
    mac = hmac.new(secret.encode(), timestamp.encode() + b"." + body, hashlib.sha256)
    return hmac.compare_digest(signature or "", "sha256=" + mac.hexdigest())
```

### Node.js (not executed here — no Node on the build host)

```js
const crypto = require("crypto");
function verify(secret, signature, timestamp, rawBody /* Buffer */) {
  const ts = Number(timestamp);
  if (!Number.isInteger(ts) || Math.abs(Date.now() / 1000 - ts) > 300) return false;
  const want = "sha256=" + crypto.createHmac("sha256", secret)
    .update(timestamp + ".").update(rawBody).digest("hex");
  const a = Buffer.from(signature || ""), b = Buffer.from(want);
  return a.length === b.length && crypto.timingSafeEqual(a, b);
}
```

### PHP (not executed here — no PHP on the build host)

```php
function verify(string $secret, string $signature, string $timestamp, string $rawBody): bool {
    if (!ctype_digit($timestamp) || abs(time() - (int)$timestamp) > 300) return false;
    $want = 'sha256=' . hash_hmac('sha256', $timestamp . '.' . $rawBody, $secret);
    return hash_equals($want, $signature);
}
// $rawBody = file_get_contents('php://input');
```

## Retries

Any non-2xx answer, timeout (10 s) or connection error is retried with exponential backoff:
`WEBHOOK_RETRY_BASE` (30 s) × 2^(attempt−1), ±20 % jitter, capped at 6 h, up to
`WEBHOOK_MAX_ATTEMPTS` (15 attempts ≈ 1.5 days). Afterwards the delivery is marked `failed`
and visible in `GET /v1/webhooks/{id}/deliveries`. Events are created in the same database
transaction as the state change, so none are lost when a service restarts.
