#!/bin/sh
# Restore media files from restic into /data/media (default: latest snapshot).
#   restore-media.sh [snapshot-id]
set -eu
: "${RESTIC_REPOSITORY:=/backups/restic}"
export RESTIC_REPOSITORY
snap="${1:-latest}"
# --no-lock: restoring only reads; the repository may be mounted read-only.
restic --no-lock restore "$snap" --host media --tag media --target / --include /data/media
chown -R "${MEDIA_UID:-10001}:${MEDIA_UID:-10001}" /data/media
echo "restored media snapshot $snap: $(find /data/media -type f | wc -l) files"
