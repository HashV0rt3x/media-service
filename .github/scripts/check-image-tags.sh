#!/usr/bin/env bash
# Fails unless every deploy image tag in a job that can push images (permissions: packages: write)
# is enabled only by a push to main. Production pulls :main and deploys sha- tags, so a manual
# run, a pull request, a v* tag or any other event must never push them. Deploy tags:
# type=ref,event=branch (:main), type=raw,value=latest, type=edge, type=sha (:sha-…). Version
# tags (type=semver, only on a v* tag) are not checked. The push job checks the computed tags
# again at run time (check-push-tags.sh).
#   .github/scripts/check-image-tags.sh [workflow files…]   (default: every workflow)
set -euo pipefail
GUARD="enable=\${{ github.event_name == 'push' && github.ref == 'refs/heads/main' }}"
files=("$@")
if [ "${#files[@]}" -eq 0 ]; then
  mapfile -t files < <(find .github/workflows -type f \( -name '*.yml' -o -name '*.yaml' \) | sort)
fi
bad=0
moving=0
for f in "${files[@]}"; do
  # Pass 1 finds the jobs with "packages: write"; pass 2 checks their deploy tags.
  out=$(awk -v guard="$GUARD" -v file="$f" '
    FNR == 1 { pass++; injobs = 0; job = "" }
    /^jobs:/ { injobs = 1; next }
    injobs && /^[^ #]/ { injobs = 0; job = "" }
    injobs && /^  [A-Za-z0-9_-]+:[[:space:]]*$/ { job = $1; sub(/:$/, "", job); next }
    pass == 1 && injobs && job != "" && /packages:[[:space:]]*write/ { pushes[job] = 1 }
    pass == 2 && injobs && (job in pushes) && /type=(ref,event=branch|raw,value=latest|edge|sha)/ {
      moving++
      if (index($0, guard) == 0) {
        line = $0; sub(/^[[:space:]]+/, "", line)
        printf "::error file=%s,line=%d::job %s pushes a deploy image tag on events other than a push to main: %s (add %s)\n", file, FNR, job, line, guard
        bad = 1
      }
    }
    END { printf "MOVING %d %d\n", moving, bad }
  ' "$f" "$f")
  grep -v '^MOVING ' <<<"$out" || true
  read -r _ m b < <(grep '^MOVING ' <<<"$out")
  moving=$((moving + m))
  [ "$b" -eq 0 ] || bad=1
done
if [ "$moving" -eq 0 ]; then
  echo "::error::no deploy image tags found in a job with packages: write (was the push job renamed?)"
  exit 1
fi
[ "$bad" -eq 0 ] && echo "all $moving deploy image tags are pushed only from a push to main"
exit "$bad"
