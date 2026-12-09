# ADR 0015 — Resumable uploads: no offset conflicts after a broken chunk

- Status: accepted
- Date: 2026-12-09
- Fixes: "uploading large files fails with HTTP 409 around the middle of the upload"

## Context
Large uploads from the admin panel failed with `409 Conflict` part-way through. In tus a 409 on
PATCH means the request's `Upload-Offset` is not the server's offset. The production path is
long: browser → TLS proxy (nginx on another host) → SSH reverse tunnel → media nginx → api
(tusd as a library, file store). Every hop streams request bodies (no request buffering), so
a chunk that is in flight when the browser's connection breaks is still partly inside the
hops and keeps arriving at the api after the browser has given up on it.

## Root cause (reproduced, then fixed)
1. **tusd ran without a locker.** tusd only serialises requests for one upload when the store
   composer has a locker; ours did not. The PATCH whose client connection broke kept running
   on the server and kept appending the bytes still in flight. Meanwhile the client continued:
   - Chrome and Firefox **re-send the failed request on their own** (it was on a reused
     keep-alive connection), i.e. the same chunk with the *old* `Upload-Offset`;
   - tus-js-client (and WebKit, which does not re-send) asks `HEAD` and PATCHes from the offset
     it gets — but the stale PATCH moves the offset on right after.

   Either way the new PATCH and the stale one race: `409`, or both append to the same file.
   With `e2e/run_tus_offset.sh` against the old build, Chrome saw 22 × 409 for one 300 MB
   file, finished the upload "successfully", and **the stored file was not identical to the
   source** (silent corruption, ffprobe would then reject or mis-read it).
2. **Two api replicas in the Swarm stack** (`replicas: 2`, `order: start-first`). Even with a
   lock, an in-process lock does not span processes: a retry landing on the other replica
   races the first one again.
3. Contributing: the chunk size was hard-coded (8 MiB), the client gave up after six quick
   retries (~40 s) and did not retry 429.

The tus client itself never "blindly" retried with an old offset: tus-js-client always
resumes with `HEAD`. The stale offsets came from the browsers' transparent re-send and from
the server-side race, so the fix has to be on the server; the client changes make it robust.

## Decision
### Server
- `internal/tusstore.Composer(dir)`: file store **plus an in-memory tusd locker**, one locker
  per directory shared by every tus handler of the process (`/v1/uploads` and the compatible
  uploader). A new request for an upload (HEAD or PATCH) asks the current holder to stop; the
  stale PATCH saves what it received and releases the upload, so `HEAD` reports the real offset.
- `tusstore.ResumeStalePatch`: a PATCH whose `Upload-Offset` is **behind** the stored offset
  (the browser's re-send of a chunk that was partly stored) is continued instead of answered
  409: under the upload's lock it reads the stored offset, reads and drops the part of the body
  the server already has, rewrites `Upload-Offset`/`Content-Length` and hands the rest to tusd.
  A tus upload is immutable at a given offset, so the dropped bytes are the ones already stored
  and each byte is written once. This deviates from strict tus (which requires 409); every tus
  client handles the 204 + `Upload-Offset` answer. A PATCH *ahead* of the stored offset still
  gets 409 (the client asks HEAD). Each continued PATCH increments
  `media_tus_stale_patch_resumed_total` (a measure of flaky client links).
- **Exactly one api process** while uploads are on local storage: the api holds a Postgres
  session advisory lock for its lifetime (`internal/instancelock`). A second api on the same
  database waits 30 s (an old container shutting down) and then refuses to start; if the lock
  is lost and taken by someone else, the api shuts down. `deploy/stack.yml`: `replicas: 1`,
  `order: stop-first`; `docs/deploy.md` explains it. Scaling out needs shared upload storage and
  a shared locker first (S3/SeaweedFS phase).

### nginx
- A dedicated `location /v1/uploads` in `media-locations.inc.template` (dev and prod use the
  same template): request and response buffering off, HTTP/1.1 upstream, unlimited body size
  (≥ any chunk; the api enforces `MAX_UPLOAD_BYTES`), `client_body_timeout 120s` (per read),
  1 h proxy timeouts. `deploy/nginx/edge-proxy.conf.example` is the matching block for the TLS
  proxy in front.

### Admin client (`web/admin/static/tus-safe.js`, used by the upload page and the tracks tab)
- Chunk size from the server: `UPLOAD_CHUNK_MB` (default 32, allowed 5..256) →
  `<meta name="upload-chunk-bytes">`.
- Retry on network errors, 409, 423, 429 and 5xx (not on a 409 to a creating POST); every retry
  resumes with HEAD. Exponential backoff with jitter: 0, 1, 2, 4, 8, 16, then 30 s, 15 tries;
  tus-js-client resets the count whenever the offset moved.
- At most one PATCH in flight per upload: a lock named after the upload id (Web Locks API, which
  spans tabs; a localStorage lease where it is missing) is held for the life of the tus.Upload;
  the queue never starts a second tus.Upload for an item, and a second tab waits.

## Alternatives
- tusd `filelocker` on the shared disk: its stale-lock detection is by PID, and every api
  container is PID 1, so a dead container's lock looks alive; rejected.
- Fixing only the client: the browsers' transparent re-send cannot be switched off from page
  scripts; rejected.
- Shared storage + distributed locker now: right for scaling out, not needed for one node;
  deferred to the S3/SeaweedFS phase.

## Tests
- `internal/tusstore` `TestBrokenPatchOffsetMismatch`: a PATCH cut mid-chunk that keeps
  delivering late bytes, followed by a HEAD retry or by a browser-style re-send; the old
  composer gets 409/corruption, the new one finishes byte-identical without 409 (5 cases).
- `internal/instancelock` integration test: a second holder is refused, a replacement waits for
  the old one, a lost lock taken by someone else is reported.
- `e2e/run_tus_offset.sh` + `e2e/tus_cut_proxy.py` + `e2e/tus_offset_e2e.py`: isolated api and
  Postgres, a TLS proxy that resets the browser's connection in the middle of a chunk while the
  stale PATCH stays alive, Chrome/Firefox/WebKit, 2 GB and 5 GB files, optional throttling:
  every file finishes, no 409, the upload continues from the server's offset, the stored file is
  byte-identical.
