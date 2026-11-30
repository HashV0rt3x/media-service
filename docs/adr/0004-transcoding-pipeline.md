# ADR 0004 — Transcoding pipeline: per-rendition ffmpeg runs, fast publish, safe inputs

- Status: accepted
- Date: 2026-11-30

## Context
Teachers want lessons watchable quickly; uploads are untrusted files; workers can crash.

## Decision
- **Validation first**: `ffprobe` with `-protocol_whitelist file` and a demuxer whitelist
  (`mov,mp4,…,matroska,webm,avi,mpegts,flv,mpeg,asf,ogg`). Playlist-type demuxers (hls, concat,
  image2, …) can never be selected, so a crafted upload can't make ffmpeg read other files/URLs.
  Policy: a real video stream, 16–7680 px, duration > 0 and ≤ tenant max, fps ≤ 240.
  Invalid input → video `failed` with a sanitised reason, job cancelled (no retries).
- **One ffmpeg run per rendition**, lowest first. After 360p the master playlist is written and
  the video becomes `ready` with `partial=true` (`video.partial_ready` webhook); each later
  rendition is appended to the master; finally `partial=false` (`video.ready`).
  Costs one extra decode per rendition — acceptable for the fast-publish benefit.
- **Ladder by short side** (360/720/1080), never upscaled; vertical and rotated phone video
  (display matrix) handled via display dimensions. H.264 + AAC-LC, HLS fMP4 (CMAF), 4 s
  segments with forced keyframes every 4 s, `-fpsmax 60`. libx264 main@3.1 / high@4.0 / high@4.2.
- **CODECS attribute** is read from the produced init segment's `avcC` box, so it is always
  correct even if the encoder changes (libopenh264 fallback on hosts without libx264).
- **Publishing order**: init + segments are stored before the media playlist, and the master is
  rewritten only after a rendition is complete — players never see dangling references.
- **Crash safety**: River retries (5 attempts, job timeout `TRANSCODE_TIMEOUT`), rescuer
  re-queues jobs of killed workers after `RESCUE_STUCK_JOBS_AFTER`; retries skip renditions
  already `ready`. If the last attempt fails after a partial publish, the video is finalised with
  the renditions it has instead of being taken offline.
- **Isolation**: argument slices only (`exec.CommandContext`, no shell), minimal environment,
  stderr tail capped, ffmpeg runs as uid 10001 in the worker container; CPU/memory limits are set
  by the orchestrator (compose `deploy.resources`, Swarm stack), `FFMPEG_THREADS` optional.

## Consequences
- The source upload is kept after transcoding (allows re-encoding later); it counts toward the
  tenant quota. HLS output is not counted (known limitation).
