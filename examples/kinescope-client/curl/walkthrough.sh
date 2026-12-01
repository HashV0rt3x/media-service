#!/usr/bin/env bash
# Kinescope API walkthrough with curl + jq, written only from the public documentation
# (docs.kinescope.com). Creates a project and folder, uploads a video twice (single request and
# /v2/init + tus), waits for processing, updates/lists/moves videos, adds a subtitle, makes a
# frame poster active, creates and deletes a webhook, and cleans up. Exits non-zero on the first
# unexpected answer.  Usage: ./walkthrough.sh [env-file]   (see env.example)
set -euo pipefail
ENV_FILE=${1:-env}
[ -f "$ENV_FILE" ] && source "$ENV_FILE"
: "${KINESCOPE_API:?}" "${KINESCOPE_UPLOADER:?}" "${KINESCOPE_TOKEN:?}" "${SAMPLE_VIDEO:?}"
API=${KINESCOPE_API%/}; UP=${KINESCOPE_UPLOADER%/}
AUTH=(-H "Authorization: Bearer $KINESCOPE_TOKEN")
step() { printf '• %s\n' "$*"; }
fail() { printf 'FAILED: %s\n' "$*" >&2; exit 1; }

# call METHOD URL [curl args…] → prints the body; fails on a non-2xx status
call() {
  local method=$1 url=$2; shift 2
  local out status
  out=$(curl -sS -X "$method" "${AUTH[@]}" -w '\n%{http_code}' "$url" "$@") || fail "$method $url: curl error"
  status=${out##*$'\n'}; out=${out%$'\n'*}
  [[ $status == 2* ]] || fail "$method $url: HTTP $status: $out"
  printf '%s' "$out"
}
jcall() { local m=$1 u=$2 b=$3; call "$m" "$u" -H 'Content-Type: application/json' --data "$b"; }

PROJECT= FOLDER= V1= V2=
cleanup() {
  for v in $V1 $V2; do curl -s -o /dev/null -X DELETE "${AUTH[@]}" "$API/v1/videos/$v" || true; done
  [ -n "$FOLDER" ] && curl -s -o /dev/null -X DELETE "${AUTH[@]}" "$API/v1/projects/$PROJECT/folders/$FOLDER" || true
  [ -n "$PROJECT" ] && curl -s -o /dev/null -X DELETE "${AUTH[@]}" "$API/v1/projects/$PROJECT" && step "cleaned up" || true
}
trap cleanup EXIT

n=$(call GET "$API/v1/projects?page=1&per_page=10" | jq '.data | length'); step "listed $n projects"
PROJECT=$(jcall POST "$API/v1/projects" "{\"name\":\"curl-sample-$(date +%s)\",\"privacy_type\":\"anywhere\",\"privacy_domains\":[]}" | jq -r .data.id)
step "created project $PROJECT"
FOLDER=$(jcall POST "$API/v1/projects/$PROJECT/folders" '{"name":"module-1"}' | jq -r .data.id)
step "created folder $FOLDER"

# upload 1: single request, metadata in headers
V1=$(call POST "$UP/v2/video" -H "X-Parent-ID: $FOLDER" -H "X-Video-Title: Lesson 1 (curl)" -H "X-File-Name: lesson1.mp4" \
     -H "Content-Type: video/mp4" --data-binary @"$SAMPLE_VIDEO" | jq -r .data.id)
step "uploaded $V1 in one request"

# upload 2: /v2/init, then tus to the returned endpoint (no token there)
size=$(stat -c %s "$SAMPLE_VIDEO"); half=$((size / 2))
init=$(jcall POST "$UP/v2/init" "{\"type\":\"video\",\"parent_id\":\"$PROJECT\",\"title\":\"Lesson 2 (tus)\",\"filename\":\"lesson2.mp4\",\"filesize\":$size}")
V2=$(jq -r .data.id <<<"$init"); EP=$(jq -r .data.endpoint <<<"$init")
tmp=$(mktemp -d); trap 'rm -rf "$tmp"; cleanup' EXIT
head -c "$half" "$SAMPLE_VIDEO" >"$tmp/a"; tail -c +"$((half + 1))" "$SAMPLE_VIDEO" >"$tmp/b"
off() { curl -sS -I -H 'Tus-Resumable: 1.0.0' "$EP" | tr -d '\r' | awk -F': ' 'tolower($1)=="upload-offset"{print $2}'; }
for part in a:0 b:$half; do
  f=${part%%:*}; o=${part##*:}
  [ "$(off)" = "$o" ] || fail "tus offset $(off), want $o"
  code=$(curl -sS -o /dev/null -w '%{http_code}' -X PATCH -H 'Tus-Resumable: 1.0.0' -H "Upload-Offset: $o" \
         -H 'Content-Type: application/offset+octet-stream' --data-binary @"$tmp/$f" "$EP")
  [ "$code" = 204 ] || fail "tus PATCH: HTTP $code"
done
step "uploaded $V2 with tus in two chunks"

wait_done() {
  local id=$1 st
  for _ in $(seq 300); do
    st=$(call GET "$API/v1/videos/$id" | jq -r .data.status)
    case $st in done) return 0 ;; error|aborted) fail "video $id: $st" ;; esac
    sleep 2
  done
  fail "video $id still $st"
}
wait_done "$V1"; wait_done "$V2"
v=$(call GET "$API/v1/videos/$V1")
step "video $V1 is done ($(jq -r .data.duration <<<"$v") s); embed_link $(jq -r .data.embed_link <<<"$v")"

t=$(jcall PATCH "$API/v1/videos/$V1" '{"title":"Lesson 1","description":"updated"}' | jq -r .data.title)
[ "$t" = "Lesson 1" ] || fail "update: title $t"
n=$(call GET "$API/v1/videos?project_id=$PROJECT&status%5B%5D=done&order=created_at.desc&per_page=10" | jq '.data | length')
[ "$n" = 2 ] || fail "list: $n videos"
step "updated a title and listed $n done videos"
f=$(jcall PUT "$API/v1/videos/$V2/move" "{\"project_id\":\"$PROJECT\",\"folder_id\":\"$FOLDER\"}" | jq -r .data.folder_id)
[ "$f" = "$FOLDER" ] || fail "move: folder $f"
step "moved $V2 into the folder"

if [ -n "${SAMPLE_SUBTITLE:-}" ]; then
  S=$(call POST "$API/v1/videos/$V1/subtitles" -F language=uz -F "description=O'zbekcha" -F "file=@$SAMPLE_SUBTITLE" | jq -r .data.id)
  jcall PATCH "$API/v1/videos/$V1/subtitles/$S" '{"description":"Uzbek"}' >/dev/null
  step "added and renamed subtitle $S"
fi

P=$(jcall POST "$API/v1/videos/$V1/posters" '{"from_time":1}' | jq -r .data.id)
for _ in $(seq 60); do
  st=$(call GET "$API/v1/videos/$V1/posters/$P" | jq -r .data.status)
  [ "$st" = done ] && break; [ "$st" = error ] && fail "poster failed"; sleep 1
done
a=$(call POST "$API/v1/videos/$V1/posters/$P/active" | jq -r .data.active)
[ "$a" = true ] || fail "active poster"
step "made frame poster $P active"

W=$(jcall POST "$API/v1/webhooks" '{"name":"sample","endpoint":"https://example.com/hooks/video","login":"user","password":"secret","events":["media.update.status"]}')
[ "$(jq -r .data.password <<<"$W")" != secret ] || fail "webhook password returned in clear"
call DELETE "$API/v1/webhooks/$(jq -r .data.id <<<"$W")" >/dev/null
step "created and deleted a webhook"
echo "OK"
