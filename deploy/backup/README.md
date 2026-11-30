# Backups and restore

| what | how | when | kept |
|------|-----|------|------|
| Postgres (all metadata, queue, webhook history) | `pg-backup.sh`: `pg_dump -Fc`, archive verified with `pg_restore --list`, `.sha256` next to it | every 6 h (`BACKUP_INTERVAL`) | 14 days (`BACKUP_RETENTION_DAYS`) |
| Media volume (`/data/media`: HLS, posters, sources, tenant logos) | `media-backup.sh`: restic snapshot (AES-256 encrypted, deduplicated, incremental), `restic check` 1 % sample | every 6 h | 7 daily, 4 weekly, 6 monthly |
| Secrets (`TOKEN_SECRET`, `SECURE_LINK_SECRET`, `WEBHOOK_ENCRYPTION_KEY`, `RESTIC_PASSWORD`, DB password) | **not** in these backups — keep them in the operator's password manager / vault | on change | — |

Without `WEBHOOK_ENCRYPTION_KEY` restored webhook secrets can't be decrypted (tenants must
re-register endpoints); without `RESTIC_PASSWORD` media backups are unreadable.

The dump runs first, then the media snapshot, so the snapshot always contains every file the
dump references (Put is atomic; deleted videos may leave extra files, harmless).

**Production:** point `RESTIC_REPOSITORY` at an off-host target (`sftp:backup@host:/media`,
`s3:https://…`) and copy `pg/` dumps off-host too — a backup on the same disk is not a backup.

## Restore (tested procedure — see docs/PROGRESS.md, Phase 9)

Into a **fresh** deployment (empty database and media volume) on a new host or after stopping
the old project (same ports), with the same secrets. With the
root `docker-compose.yml` the backups live in the `<project>_backups` volume (default
`media-service_backups`); a fresh project (here `media-restore`) gets new, empty volumes:

```sh
B=media-service_backups                              # volume holding pg/ and restic/
P="docker compose -p media-restore --profile full"

# 1. create the stack without starting the app, start only Postgres (+ prepare: volume owner)
$P up --no-start && $P up -d --wait postgres && $P up prepare

# 2. database (verifies the checksum, refuses a non-empty database)
$P run --rm --no-deps --entrypoint /bin/sh -v $B:/backups:ro pg-backup /backup/restore-pg.sh

# 3. media (latest snapshot; pass a snapshot id to pick another)
docker run --rm -e RESTIC_PASSWORD -v media-restore_media:/data/media -v $B:/backups:ro \
  -v "$PWD/deploy/backup:/backup:ro" --entrypoint /bin/sh restic/restic:0.19.1 /backup/restore-media.sh

# 4. start everything (migrate reports "nothing to do")
$P up -d --wait
```

Check: `/readyz` 200, `GET /v1/videos` with an existing API key, a playback URL plays
(`make e2e MEDIA_BASE_URL=… MEDIA_VIDEO_ID=…`).

Point-in-time recovery between dumps is not provided (max data loss = 6 h of metadata);
WAL archiving (e.g. pgBackRest) is the next step if that's not acceptable.
