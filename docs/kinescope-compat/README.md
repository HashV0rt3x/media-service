# Kinescope-compatible API

A customer integrated with Kinescope switches to media-service by changing base URLs and the API
token. This folder documents it:

| File | What |
|------|------|
| [contract.md](contract.md) | The interface, derived only from docs.kinescope.com, with sources; §15 differences, §16 open points |
| [kinescope-compat.yaml](kinescope-compat.yaml) | OpenAPI 3.0 of every in-scope operation (used by the contract tests) |
| [../adr/0013-kinescope-compatible-api.md](../adr/0013-kinescope-compatible-api.md) | Decisions and security trade-offs |
| [e2e-results/](e2e-results/), [screenshots/](screenshots/) | Browser and sample-client runs |
| [../../examples/kinescope-client/](../../examples/kinescope-client/) | curl walkthrough, Go client, IFrame API demo page |

## Operator setup

1. DNS + TLS for three (or four) names pointing at nginx, e.g. `api.video.example.uz`,
   `uploader.video.example.uz`, `player.video.example.uz` (optionally a separate script host).
   nginx forwards every host to the API process; `/hls/` is served by nginx on all of them.
2. Environment of the api container:
   `COMPAT_API_HOST`, `COMPAT_UPLOADER_HOST`, `COMPAT_PLAYER_HOST` [, `COMPAT_PLAYER_SCRIPT_HOST`]
   (host names; `:port` only when not 80/443). URLs use the scheme of `PUBLIC_BASE_URL`.
3. Per customer tenant (admin panel → tenant → "Compatibility API settings", or
   `mediactl tenant set-compat --id T [--strict-done] [--stable-hls-link] [--tokenless-embed]`):
   - `compat_tokenless_embed` — needed for plain `embed_link`/`play_link` iframes (platform admin only);
   - `compat_stable_hls_link` — only if the customer stores `hls_link`;
   - `compat_strict_done` — report `done` only when every quality is ready.
4. A token: admin panel → API keys → "Compatibility API tokens", or
   `mediactl compat-token create --tenant T --name lms [--scopes read,write,delete]` (shown once).

## Customer switch-over

| Kinescope | media-service |
|-----------|---------------|
| `https://api.kinescope.io` | `https://<COMPAT_API_HOST>` |
| `https://uploader.kinescope.io` | `https://<COMPAT_UPLOADER_HOST>` |
| `https://kinescope.io/embed/<id>`, `https://kinescope.io/<id>` | `https://<COMPAT_PLAYER_HOST>/embed/<id>`, `/<id>` |
| `https://player.kinescope.io/latest/iframe.player.js` | `https://<COMPAT_PLAYER_SCRIPT_HOST>/latest/iframe.player.js` |
| API token | our compat token |

Webhooks must be re-created (`POST /v1/webhooks`); they carry the same payload plus our signature
headers (`X-Signature`, see docs/webhooks.md). Pages that embed domain-restricted videos must send
a Referer (no `Referrer-Policy: no-referrer`).

## Moving existing videos

```sh
docker compose exec -e KINESCOPE_API_TOKEN=<customer token> api \
  mediactl import kinescope --tenant <tenant id> --report /tmp/import.json        # dry run
docker compose exec -e KINESCOPE_API_TOKEN=<customer token> api \
  mediactl import kinescope --tenant <tenant id> --apply --report /tmp/import.json
```

Ids of projects, folders and videos stay the same (old numeric/base58 links become aliases), so
stored ids and embed links keep working. The run stops before writing anything if an id is
already used. Re-running continues where it stopped. Videos whose file the Kinescope API does not
offer are listed in the report — download them from the Kinescope dashboard and upload them.

## Tests

- `go test ./internal/kinescopecompat/...` (with `TEST_DATABASE_URL`): contract tests for all 47
  operations, tenant isolation, scopes, status mapping, the D7/D8 matrix, uploads, the sample Go
  client with real transcoding.
- `go test ./internal/kinescopeimport/...`: importer against a mock Kinescope server.
- Browsers: `e2e/compat_player_e2e.py` (see its header).
