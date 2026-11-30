#!/bin/sh
# Restore a pg_dump archive into an EMPTY database (fresh deployment / restore drill).
#   restore-pg.sh /backups/pg/media-<ts>.dump      (default: newest dump)
# Env as in pg-backup.sh. Verifies the checksum first.
set -eu
: "${PGHOST:=postgres}" "${PGUSER:=media}" "${PGDATABASE:=media}"
export PGHOST PGUSER PGDATABASE
if [ -n "${PGPASSWORD_FILE:-}" ]; then PGPASSWORD="$(cat "$PGPASSWORD_FILE")"; export PGPASSWORD; fi
dump="${1:-$(ls -1 /backups/pg/media-*.dump | sort | tail -n 1)}"
(cd "$(dirname "$dump")" && sha256sum -c "$(basename "$dump").sha256")
tables=$(psql -Atc "select count(*) from information_schema.tables where table_schema='public'")
if [ "$tables" != 0 ]; then
  echo "refusing to restore: database $PGDATABASE is not empty ($tables tables)" >&2
  exit 1
fi
pg_restore --no-owner --exit-on-error --dbname="$PGDATABASE" "$dump"
echo "restored $(basename "$dump"): $(psql -Atc 'select count(*) from videos') videos, $(psql -Atc 'select count(*) from renditions') renditions"
