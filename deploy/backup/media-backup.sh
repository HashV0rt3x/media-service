#!/bin/sh
# Media backup loop with restic (encrypted, deduplicated, incremental): snapshot /data/media
# every BACKUP_INTERVAL seconds, keep 7 daily / 4 weekly / 6 monthly snapshots.
# Env: RESTIC_REPOSITORY (default /backups/restic; use sftp:/s3: off-host in production),
#      RESTIC_PASSWORD or RESTIC_PASSWORD_FILE. ONCE=1 runs one snapshot and exits.
set -eu
trap "exit 0" TERM INT
: "${BACKUP_INTERVAL:=21600}" "${RESTIC_REPOSITORY:=/backups/restic}"
export RESTIC_REPOSITORY
restic cat config >/dev/null 2>&1 || restic init

backup() {
  # tusd .info files are recreated state of in-flight uploads; everything else is needed.
  restic backup --host media --tag media --exclude '/data/media/uploads/*.info' /data/media
  restic forget --host media --tag media --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune
  restic check --read-data-subset=1%
}

if [ "${ONCE:-0}" = 1 ]; then backup; exit 0; fi
while true; do
  backup || echo '{"level":"ERROR","msg":"media backup failed"}'
  sleep "$BACKUP_INTERVAL"
done
