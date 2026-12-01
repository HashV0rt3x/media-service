#!/usr/bin/env bash
# Fails if an image's filesystem contains files that must never ship in an image:
#   .env / .env.*            environment files with secrets
#   *.dump                   database dumps
#   *.key, *.pem             private keys and certificates (CA trust stores are allowed)
#   backup folders           any "backups/" directory, top-level backup locations (/backup,
#                            /backups, /data/backup…, /var/backups/*), and the repo's
#                            deploy/backups, deploy/backups-restore-drill and deploy/certs paths
#                            (a singular "backup" deeper down is allowed: Postgres ships its own
#                            source module bitcode/postgres/backup/*.bc)
# Usage: image-secret-check.sh <image-ref>   (the image must be in the local docker store)
set -euo pipefail
image="$1"
cid=$(docker create "$image" /nonexistent)
trap 'docker rm -f "$cid" >/dev/null' EXIT
list=$(mktemp)
docker export "$cid" | tar -tf - | sed 's|^\./||' >"$list"
echo "checked $(wc -l <"$list") paths in $image"

# CA bundles and trust stores are public certificates, not secrets.
allow='^(etc/ssl/certs/|etc/ssl/cert\.pem$|etc/ssl1\.1/cert\.pem$|etc/ssl1\.1/certs/|etc/ca-certificates/|usr/share/ca-certificates/|usr/local/share/ca-certificates/|etc/pki/ca-trust/|etc/pki/tls/certs/|usr/lib/ssl/certs|usr/lib/ssl/cert\.pem$)'
patterns=(
  '(^|/)\.env$'
  '(^|/)\.env\.[^/]+$'
  '\.dump$'
  '\.key$'
  '\.pem$'
  '(^|/)deploy/backups(-restore-drill)?(/|$)'
  '(^|/)deploy/certs(/|$)'
  '(^|/)backups/[^/]+'
  '^(backup|data/backups?|srv/backups?|var/backups)/[^/]+'
)
found=0
for p in "${patterns[@]}"; do
  hits=$(grep -E "$p" "$list" | grep -Ev "$allow" || true)
  if [ -n "$hits" ]; then
    echo "::error title=Forbidden file in image::$image contains paths matching '$p':"
    echo "$hits" | head -50
    found=1
  fi
done
if [ "$found" -ne 0 ]; then
  exit 1
fi
echo "no secret-like files found"
