# Migrating from Kinescope {#migration}

An integration that works with Kinescope stays the same: only the addresses and the token change.

| Kinescope | media-service |
|---|---|
| `https://api.kinescope.io` | `{{COMPAT_API}}` |
| `https://uploader.kinescope.io` | `{{COMPAT_UPLOADER}}` |
| `https://kinescope.io/embed/…`, `https://kinescope.io/…` | `{{PLAYER}}/embed/…`, `{{PLAYER}}/…` |
| `https://player.kinescope.io/latest/iframe.player.js` | `{{PLAYER}}/latest/iframe.player.js` |
| API token | the UUID token we issue |

Re-create your webhooks (`POST /v1/webhooks`): same payload, plus our `X-Signature` headers.

```curl ref=compat.listProjects
```

## Differences

Features outside our scope (live, Speak, DRM, analytics and others) answer `501` with code `501501`:

```curl ref=compat.outOfScope
```

Deliberate differences (from the specification):

@@differences@@

## Moving existing videos

We copy the projects, folders, videos, subtitles and posters of your Kinescope account with the `mediactl import kinescope` tool:

1. Give us a read-only Kinescope token.
2. First a dry run: nothing is written; the report shows what will be copied, what cannot be, and any id collisions.
3. We review the report together, then run the real import (`--apply`). If it stops, the same command continues.
4. Project, folder and video ids are kept; old numeric and base58 links keep working. Videos whose file the Kinescope API does not offer are listed separately in the report.

## Cleaning up test data

A project or folder can only be deleted when it is empty (otherwise `409`). Delete the videos first:

```curl ref=compat.deleteVideo2
```

```curl ref=compat.deleteVideo3
```

```curl ref=compat.deleteVideo4
```
