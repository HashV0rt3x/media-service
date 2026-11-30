#!/bin/sh
# Postgres logical backup loop: pg_dump (custom format) every BACKUP_INTERVAL seconds into
# /backups/pg, keep BACKUP_RETENTION_DAYS days. ONCE=1 runs a single backup and exits.
# Env: PGHOST PGUSER PGDATABASE and PGPASSWORD or PGPASSWORD_FILE.
set -eu
trap "exit 0" TERM INT
: "${BACKUP_INTERVAL:=21600}" "${BACKUP_RETENTION_DAYS:=14}" "${PGHOST:=postgres}" "${PGUSER:=media}" "${PGDATABASE:=media}"
export PGHOST PGUSER PGDATABASE
if [ -n "${PGPASSWORD_FILE:-}" ]; then PGPASSWORD="$(cat "$PGPASSWORD_FILE")"; export PGPASSWORD; fi
dir=/backups/pg
mkdir -p "$dir"

backup() {
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  out="$dir/media-$ts.dump"
  pg_dump --format=custom --compress=6 --no-owner --file="$out.partial"
  pg_restore --list "$out.partial" >/dev/null   # the archive must be readable
  sha256sum "$out.partial" | sed "s|$out.partial|$(basename "$out")|" > "$out.sha256"
  mv "$out.partial" "$out"
  find "$dir" -name 'media-*.dump*' -type f -mtime +"$BACKUP_RETENTION_DAYS" -delete
  echo "{\"level\":\"INFO\",\"msg\":\"postgres backup done\",\"file\":\"$(basename "$out")\",\"bytes\":$(wc -c < "$out")}"
}

if [ "${ONCE:-0}" = 1 ]; then backup; exit 0; fi
while true; do
  backup || echo '{"level":"ERROR","msg":"postgres backup failed"}'
  sleep "$BACKUP_INTERVAL"
done
