#!/usr/bin/env bash
# Fails if any `uses:` in the workflows (or local composite actions) is not pinned to a full
# 40-character commit SHA with a version comment, e.g.
#   uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
# Allowed without a SHA: local actions (./path) and docker images pinned by digest.
set -euo pipefail
dirs=()
for d in .github/workflows .github/actions; do [ -d "$d" ] && dirs+=("$d"); done
[ "${#dirs[@]}" -gt 0 ] || { echo "::error::no .github/workflows directory"; exit 1; }
files=$(find "${dirs[@]}" -type f \( -name '*.yml' -o -name '*.yaml' \) | sort)
count=0
bad=0
while IFS= read -r f; do
  while IFS= read -r hit; do
    line=${hit%%:*}
    ref=$(sed -E 's/^[^:]*:[[:space:]]*-?[[:space:]]*uses:[[:space:]]*//' <<<"$hit")
    case "$ref" in
      ./*) continue ;;                                   # local action
      docker://*@sha256:*) continue ;;                   # image pinned by digest
    esac
    if ! grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[0-9a-f]{40}[[:space:]]+#[[:space:]]*v?[0-9]+(\.[0-9]+)*' <<<"$ref"; then
      echo "::error file=$f,line=$line::action not pinned to a full commit SHA with a version comment: $ref"
      bad=1
    fi
    count=$((count + 1))
  done < <(grep -nE '^[[:space:]]*-?[[:space:]]*uses:' "$f" || true)
done <<<"$files"
if [ "$bad" -eq 0 ]; then
  echo "all $count action references are pinned to commit SHAs"
fi
exit "$bad"
