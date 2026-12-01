# Authentication {#auth}

Every request sends `Authorization: Bearer <key>`. Keys are stored only as hashes and compared in constant time.

## API keys

- Format: `msk_` + a 12-character prefix + a secret part. Created and revoked on the **API keys** page of the admin panel.
- A key acts for the whole company (create and delete videos, webhooks).
- Uploads get an `upload.token`: it allows the upload of one video's file only and expires after 24 hours.

## Kinescope-compatible tokens

- Format: a UUID (e.g. `e51e55a1-…`). Created in the **Compatibility API tokens** section of the admin panel.
- Permissions: `read` (GET), `write` (POST, PUT, PATCH), `delete` (DELETE). A system that only lists videos needs only `read`.
- These tokens work only on the Kinescope-compatible API hosts.

## Rotating keys

1. Create a new key.
2. Update the setting on your server and deploy.
3. Check that the old key is no longer used (the page shows "last used") and revoke it.

## Never put a key in the browser

> A key is your whole company account. Do not put it into JavaScript, a mobile app or HTML. Give the browser only the short-lived `embed_url` your server obtained, or a token-less player link.

Many attempts with a wrong key are blocked per IP for a while (`429`).
