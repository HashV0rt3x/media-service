# ADR 0007 — Webhook delivery: transactional outbox, HMAC signatures, SSRF guard

- Status: accepted
- Date: 2026-11-30

## Decision
- **Outbox in the same transaction.** `webhook.Publisher` implements `video.Events`; the video
  service calls it inside the transaction that changes the state, inserting one
  `webhook_deliveries` row and one River job per subscribed endpoint. No event is lost or
  emitted for a rolled-back change.
- **Per-endpoint secret** `whsec_<32 random bytes>`, returned once, stored AES-256-GCM encrypted
  (`WEBHOOK_ENCRYPTION_KEY`) with the tenant id as AAD (a ciphertext copied to another tenant's
  row won't decrypt).
- **Signature** `X-Signature: sha256=hex(HMAC-SHA256(secret, "<X-Webhook-Timestamp>.<raw body>"))`;
  timestamp in the MAC gives replay protection (receivers reject > 5 min skew).
  `X-Webhook-ID` is the event id for idempotency.
- **Retries** via River: `base × 2^(n−1)` ±20 % jitter, capped at 6 h, 15 attempts by default;
  each attempt updates status / attempts / last status code / last error on the delivery row,
  exposed at `GET /v1/webhooks/{id}/deliveries`. At-least-once, unordered.
- **SSRF guard**: https only; at registration and again in the dialer *after DNS resolution*
  only public unicast addresses are allowed (blocks loopback, RFC1918, link-local/metadata,
  CGNAT, ULA, multicast, NAT64…), no redirects, no environment proxies, 10 s timeout, response
  body capped at 1 KiB. `WEBHOOK_ALLOW_PRIVATE=true` disables this for local development only.

## Consequences
- A receiver outage up to ~1.5 days loses nothing; longer outages leave `failed` deliveries
  visible in the history (manual replay endpoint: future work).
- Payload is stored as `jsonb`, so the sent body is Postgres' canonical rendering — receivers
  must verify the raw bytes (documented).
