#!/usr/bin/env bash
# The push job's last check before anything is pushed: fails on every computed tag that this
# event and ref may not push. Production pulls :main, so a tag that slips past the workflow's
# enable= conditions (a new tag rule, a changed trigger) stops here instead of moving it.
#   push to main      → main, latest, sha-<hex> only
#   push of a v* tag  → its version tags only (X.Y.Z, X.Y, X.Y.Z-pre)
#   anything else     → nothing
# Input (environment): TAGS (one image:tag per line, docker/metadata-action's output), EVENT
# (github.event_name), REF (github.ref).
set -euo pipefail
: "${TAGS?}" "${EVENT?}" "${REF?}"

if [ "$EVENT" = push ] && [ "$REF" = refs/heads/main ]; then
  allowed='^(main|latest|sha-[0-9a-f]{7,40})$'
elif [ "$EVENT" = push ] && [[ $REF == refs/tags/v* ]]; then
  allowed='^[0-9]+\.[0-9]+(\.[0-9]+(-[0-9A-Za-z.-]+)?)?$'
else
  allowed=''
fi

n=0
bad=0
while IFS= read -r t; do
  [ -n "$t" ] || continue
  n=$((n + 1))
  tag=${t##*:}
  if [ -z "$allowed" ] || ! [[ $tag =~ $allowed ]]; then
    echo "::error::$EVENT on $REF may not push $t"
    bad=1
  fi
done <<<"$TAGS"

if [ "$n" -eq 0 ]; then
  echo "::error::no tags to push for $EVENT on $REF"
  exit 1
fi
[ "$bad" -eq 0 ] && echo "$n tags allowed for $EVENT on $REF"
exit "$bad"
