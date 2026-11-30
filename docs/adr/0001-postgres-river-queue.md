# ADR 0001 — Postgres-backed job queue (River) behind a small interface

- Status: accepted
- Date: 2026-11-30

## Context
Transcoding and webhook delivery must survive worker crashes and restarts, and enqueueing must
be atomic with the state change that triggers it (an upload must never be marked `uploaded`
without a transcode job, a status change must never be committed without its webhook).
The MVP has exactly one stateful dependency: PostgreSQL.

## Decision
Use River (`riverqueue/river`, `riverpgxv5`) as the queue. Jobs are inserted with `InsertTx`
inside the same pgx transaction as the domain change (transactional outbox without a relay).
The video service depends only on a tiny `video.Jobs` interface; `internal/queue` implements it
with River. River's schema is applied by `mediactl migrate up` after the goose migrations.

## Consequences
- No Redis/RabbitMQ to operate; backups of Postgres also capture the queue.
- Crash safety: River's rescuer re-queues jobs stuck in `running` after
  `RESCUE_STUCK_JOBS_AFTER` (default `TRANSCODE_TIMEOUT + 10m`).
- Queue throughput is bounded by Postgres; fine for the pilot (jobs are minutes long).
- Swapping the queue later only touches `internal/queue`.
