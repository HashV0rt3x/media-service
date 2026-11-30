# ADR 0006 — Transcode job timeouts, rescue threshold and per-video locking

- Status: accepted (supersedes the fixed `TRANSCODE_TIMEOUT` part of ADR 0004)
- Date: 2026-11-30

## Context
A single fixed job timeout is wrong in both directions: a 4-hour lecture needs hours, a 30 s
clip should be killed within minutes if ffmpeg hangs. River's rescuer re-queues jobs that have
been `running` longer than `RescueStuckJobsAfter`; if that is ≤ the job timeout, River can
re-run a job whose worker is still busy, producing two concurrent transcodes of one video.

## Decision
1. **Duration-based deadline.** After probing (probe itself is capped at 2 min), the job runs
   under `clamp(MIN + duration × FACTOR × renditions, MIN, MAX)`
   (`TRANSCODE_TIMEOUT_MIN`=10m, `TRANSCODE_TIMEOUT_FACTOR`=3, `TRANSCODE_TIMEOUT_MAX`=6h;
   legacy `TRANSCODE_TIMEOUT` is read as MAX). River's own job timeout is MAX (hard bound).
   Deadline errors name the deadline (`context.WithTimeoutCause`), are retried, and on the last
   attempt end as `failed` with that reason (or finalise a partially published video).
2. **Rescue threshold validated at startup**: config refuses to load unless
   `RESCUE_STUCK_JOBS_AFTER > TRANSCODE_TIMEOUT_MAX` (default MAX + 15m).
3. **Idempotent retries**: finished renditions are skipped; objects are written atomically;
   a duplicate job for a video already `ready` (complete) is a successful no-op; a deleted video
   drops the job and cleans up.
4. **Per-video advisory lock**: `pg_try_advisory_lock(hash("transcode:<id>"))` on a dedicated
   connection for the whole job. If held, the job snoozes 1 min (`river.JobSnooze`) instead of
   running. Session-level, so a crashed worker's lock disappears with its connection.

## Consequences
- Jobs of a dead worker are re-run after at most MAX + 15m (6h15m by default). Lower MAX on
  deployments with short videos to recover faster; the startup check keeps the invariant.
- One pooled connection is held per running transcode (TRANSCODE_WORKERS is small).
