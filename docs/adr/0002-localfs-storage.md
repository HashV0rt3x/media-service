# ADR 0002 — Local filesystem storage behind `storage.Storage`, nginx serves from disk

- Status: accepted
- Date: 2026-11-30

## Context
The pilot runs on a few ARM64 servers. HLS delivery must be fast and Go must not stream video
bytes. An object store (SeaweedFS) is planned but not needed on day one.

## Decision
- `internal/storage.Storage` (`Put`, `Open`, `Delete`, `DeletePrefix`, `Exists`, `Size`,
  `PathFor`) with a `LocalFS` implementation. All media paths are built only inside this package;
  keys are validated (no absolute paths, no `..`, restricted charset).
- `Put` writes a temp file in the target directory, fsyncs and renames: readers (nginx) never
  see partial playlists or segments.
- Files are `0644`, directories `0755`, because nginx (another container/uid) reads them.
  Access control is done by nginx `secure_link`, not file permissions.
- The resumable-upload store (tusd `filestore`) writes into `<root>/uploads/<videoID>` via
  `LocalFS.UploadsDir()`, so `storage.UploadKey(id)` addresses the source file.
- `PathFor` exists only so ffprobe/ffmpeg can read the source; ffmpeg writes into a scratch
  `WORK_DIR` and results are copied in with `Put` (works unchanged with an S3 backend).

## Consequences
- One shared volume between api (uploads), worker (read source, write HLS) and nginx (read-only).
- Moving to SeaweedFS means a new `Storage` implementation, tusd's S3 store, and nginx proxying
  to the S3 gateway instead of `root`.
