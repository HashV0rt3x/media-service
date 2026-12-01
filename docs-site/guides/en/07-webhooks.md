# Webhooks {#webhooks}

When a video changes state, your server receives a `POST` request.

## Events

| Event | When |
|---|---|
| `video.partial_ready` | the first quality (360p) plays — the lesson can open |
| `video.ready` | all qualities are done |
| `video.failed` | the file is invalid or encoding failed (`failure_reason`) |
| `video.deleted` | the video was deleted |
| `video.tracks_updated` | an audio language or subtitle was added, changed or removed |
| `webhook.test` | `POST /v1/webhooks/{id}/test` |

```curl ref=native.createWebhook
```

`secret` (`whsec_…`) in the answer is shown once. URLs must be `https://` on a public internet address; redirects are not followed; at most 10 endpoints per company.

## Native request

```text
POST /hooks/media HTTP/1.1
Content-Type: application/json
X-Webhook-ID: 7b1c…            (event id — the same on every retry)
X-Webhook-Event: video.ready
X-Webhook-Delivery: 2f0e…
X-Webhook-Timestamp: 1796035247
X-Signature: sha256=5d41402abc…

{"id":"7b1c…","type":"video.ready","created_at":"2026-12-01T10:21:08Z","tenant_id":"…",
 "data":{"video":{"id":"…","title":"Lesson 1","status":"ready","partial":false,"duration_seconds":600.1}}}
```

## Kinescope-compatible request (media.update.status)

```json
{"event": "media.update.status", "data": {"id": "VIDEO_ID", "status": "done"}}
```

Statuses: `pending`, `uploading`, `pre-processing`, `processing`, `done`, `error` (with `message`), `aborted`. With `login` and `password` on the webhook, every request carries an HTTP Basic header; the password is never returned in answers. The payload is unchanged; the `X-Signature` headers above are added too.

## Verifying the signature

`X-Signature = "sha256=" + hex(HMAC_SHA256(secret, X-Webhook-Timestamp + "." + raw_body))`

1. Use the raw body (before JSON parsing).
2. Compare in constant time.
3. Reject timestamps more than 5 minutes old.
4. Answer `2xx` quickly (within 10 seconds); do slow work later.
5. Delivery is at least once: deduplicate on `X-Webhook-ID`. Order is not guaranteed.

openssl (body.json is the raw body you received):

```sh
SIG=$(printf '%s.' "$TIMESTAMP" | cat - body.json | openssl dgst -sha256 -hmac "$WEBHOOK_SECRET" -r | cut -d' ' -f1)
[ "sha256=$SIG" = "$SIGNATURE" ] && echo valid
```

Go:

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

Python:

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
    return hmac.compare_digest("sha256=" + mac.hexdigest(), signature or "")
```

Node.js:

```js
const crypto = require("crypto");

function verify(secret, signature, timestamp, rawBody) {
  if (!/^\d+$/.test(timestamp || "") || Math.abs(Date.now() / 1000 - Number(timestamp)) > 300) return false;
  const want = "sha256=" + crypto.createHmac("sha256", secret).update(timestamp + ".").update(rawBody).digest("hex");
  const a = Buffer.from(want), b = Buffer.from(signature || "");
  return a.length === b.length && crypto.timingSafeEqual(a, b);
}
```

PHP:

```php
function verify(string $secret, string $signature, string $timestamp, string $rawBody): bool {
    if (!ctype_digit($timestamp) || abs(time() - (int)$timestamp) > 300) return false;
    $want = 'sha256=' . hash_hmac('sha256', $timestamp . '.' . $rawBody, $secret);
    return hash_equals($want, $signature);
}
// $rawBody = file_get_contents('php://input');
```

## Retries

A non-2xx answer, a 10-second timeout or a connection error is retried: 30 s × 2^(attempt−1), ±20 %, at most 6 hours apart, up to 15 attempts (about 1.5 days). Then the delivery becomes `failed` and shows in `GET /v1/webhooks/{id}/deliveries`.

```curl ref=native.listDeliveries
```
