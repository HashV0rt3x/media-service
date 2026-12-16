#!/usr/bin/env bash
# Tests check-push-tags.sh and check-image-tags.sh: each case states whether the check must pass.
#   .github/scripts/test-tag-checks.sh
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
failed=0

push_case() { # want event ref tags…
  local want=$1 event=$2 ref=$3 got
  shift 3
  if TAGS=$(printf '%s\n' "$@") EVENT=$event REF=$ref "$dir/check-push-tags.sh" >/dev/null 2>&1; then got=pass; else got=fail; fi
  if [ "$got" != "$want" ]; then
    echo "FAIL check-push-tags: $event $ref [$*]: got $got, want $want"
    failed=1
  fi
}

I=ghcr.io/o/media-service/api
push_case pass push refs/heads/main "$I:main" "$I:sha-1a2b3c4" "$I:latest"
push_case pass push refs/tags/v1.2.0 "$I:1.2.0" "$I:1.2"
push_case pass push refs/tags/v1.3.0-rc.1 "$I:1.3.0-rc.1"
push_case fail push refs/heads/main "$I:feature"
push_case fail push refs/heads/main "$I:sha-"
push_case fail push refs/heads/main "$I:main" "$I:pr-7"
push_case fail push refs/heads/main ""
push_case fail push refs/heads/feature "$I:feature"
push_case fail push refs/heads/feature "$I:main"
push_case fail push refs/heads/mainline "$I:main"
push_case fail push refs/tags/v1.2.0 "$I:1.2.0" "$I:main"
push_case fail push refs/tags/v1.2.0 "$I:sha-1a2b3c4"
push_case fail push refs/tags/v1.2.0 "$I:latest"
push_case fail workflow_dispatch refs/heads/main "$I:main"
push_case fail workflow_dispatch refs/heads/main "$I:sha-1a2b3c4"
push_case fail workflow_dispatch refs/tags/v1.2.0 "$I:1.2.0"
push_case fail pull_request refs/pull/7/merge "$I:pr-7"
push_case fail pull_request refs/pull/7/merge "$I:main"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
GUARD="enable=\${{ github.event_name == 'push' && github.ref == 'refs/heads/main' }}"
workflow() { # tag lines of a job with packages: write
  printf 'on: push\njobs:\n  push:\n    permissions:\n      packages: write\n    steps:\n      - uses: docker/metadata-action@0\n        with:\n          tags: |\n'
  printf '            %s\n' "$@"
}
image_case() { # want file
  local want=$1 file=$2 got
  if (cd "$dir/../.." && "$dir/check-image-tags.sh" "$file") >/dev/null 2>&1; then got=pass; else got=fail; fi
  if [ "$got" != "$want" ]; then
    echo "FAIL check-image-tags: $file: got $got, want $want"
    failed=1
  fi
}
workflow "type=ref,event=branch,$GUARD" "type=sha,prefix=sha-,$GUARD" "type=semver,pattern={{version}}" >"$tmp/guarded.yml"
workflow "type=ref,event=branch,$GUARD" "type=sha,prefix=sha-,format=short" >"$tmp/sha.yml"
workflow "type=ref,event=branch" "type=sha,prefix=sha-,$GUARD" >"$tmp/branch.yml"
workflow "type=raw,value=latest,enable=\${{ github.ref == 'refs/heads/main' }}" >"$tmp/latest.yml"
workflow "type=semver,pattern={{version}}" >"$tmp/none.yml"
image_case pass "$tmp/guarded.yml"
image_case fail "$tmp/sha.yml"
image_case fail "$tmp/branch.yml"
image_case fail "$tmp/latest.yml"
image_case fail "$tmp/none.yml"
image_case pass "$dir/../workflows/ci.yml"

[ "$failed" -eq 0 ] && echo "tag checks: all cases as expected"
exit "$failed"
