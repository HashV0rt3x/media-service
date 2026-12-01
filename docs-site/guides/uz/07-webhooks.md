# Webhooklar {#webhooks}

Video holati o'zgarganda serveringizga `POST` so'rovi yuboriladi.

## Hodisalar

| Hodisa | Qachon |
|---|---|
| `video.partial_ready` | birinchi sifat (360p) ijroga tayyor — darsni ochish mumkin |
| `video.ready` | barcha sifatlar tayyor |
| `video.failed` | fayl noto'g'ri yoki kodlash muvaffaqiyatsiz (`failure_reason`) |
| `video.deleted` | video o'chirildi |
| `video.tracks_updated` | audio til yoki subtitr qo'shildi, o'zgardi yoki o'chirildi |
| `webhook.test` | `POST /v1/webhooks/{id}/test` |

```curl ref=native.createWebhook
```

Javobdagi `secret` (`whsec_…`) faqat bir marta ko'rsatiladi. Manzil `https://` va ochiq internet manzili bo'lishi kerak; yo'naltirishlar kuzatilmaydi; kompaniyaga eng ko'pi 10 ta endpoint.

## Asosiy API so'rovi

```text
POST /hooks/media HTTP/1.1
Content-Type: application/json
X-Webhook-ID: 7b1c…            (hodisa ID — qayta urinishlarda ham bir xil)
X-Webhook-Event: video.ready
X-Webhook-Delivery: 2f0e…
X-Webhook-Timestamp: 1796035247
X-Signature: sha256=5d41402abc…

{"id":"7b1c…","type":"video.ready","created_at":"2026-12-01T10:21:08Z","tenant_id":"…",
 "data":{"video":{"id":"…","title":"1-dars","status":"ready","partial":false,"duration_seconds":600.1}}}
```

## Kinescope bilan mos so'rov (media.update.status)

```json
{"event": "media.update.status", "data": {"id": "VIDEO_ID", "status": "done"}}
```

Holatlar: `pending`, `uploading`, `pre-processing`, `processing`, `done`, `error` (`message` bilan), `aborted`. Webhook yaratishda `login` va `password` berilsa, har bir so'rov HTTP Basic sarlavhasi bilan keladi; parol javoblarda hech qachon qaytarilmaydi. Payload o'zgarmaydi, lekin yuqoridagi `X-Signature` sarlavhalari ham qo'shiladi.

## Imzoni tekshirish

`X-Signature = "sha256=" + hex(HMAC_SHA256(secret, X-Webhook-Timestamp + "." + xom_tana))`

1. Xom tanani (JSON tahlilidan oldin) ishlating.
2. Doimiy vaqtda solishtiring.
3. 5 daqiqadan eski vaqt belgisini rad eting.
4. `2xx` bilan tez (10 soniya ichida) javob bering, og'ir ishni keyinga qoldiring.
5. Yetkazish "kamida bir marta": `X-Webhook-ID` bo'yicha takrorlarni olib tashlang. Tartib kafolatlanmaydi.

openssl (body.json — olingan xom tana):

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

## Qayta urinishlar

`2xx` bo'lmagan javob, 10 soniyalik kutish yoki ulanish xatosi qayta yuboriladi: 30 soniya × 2^(urinish−1), ±20 %, eng ko'pi 6 soat oraliq, 15 tagacha urinish (taxminan 1,5 kun). Keyin yetkazish `failed` bo'ladi va `GET /v1/webhooks/{id}/deliveries` da ko'rinadi.

```curl ref=native.listDeliveries
```
