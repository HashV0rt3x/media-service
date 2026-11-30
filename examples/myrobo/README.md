# MyRobo ↔ media-service integration (reference)

MyRobo (myrobo.uz) is a regular **client** of media-service through its public API. Everything
MyRobo-specific lives in this folder; the service itself knows nothing about MyRobo.

The code here is a **reference implementation** in plain Python 3 (standard library only) and
browser JavaScript. MyRobo's own stack may differ: port the same calls to it. All files were
run against a local media-service stack (see "Demo course" below).

| file | purpose |
|------|---------|
| `media_client.py` | API client: create video, resumable upload, playback URL, webhooks, signature check |
| `teacher_upload.html` | teacher uploads from the browser (tus-js-client, upload token) |
| `webhook_handler.py` | receives events, opens lessons when the video is playable |
| `student_lesson.html` | lesson page: per-student embed iframe |
| `migrate_existing.py` | one-off migration of existing lesson videos (idempotent, resumable) |

## 1. One-time setup (media-service operator)

```sh
# on a media-service host (inside the api container):
mediactl tenant create --name MyRobo --domains "myrobo.uz,*.myrobo.uz" \
    --max-upload-bytes 10737418240 --max-duration-seconds 14400 --quota-bytes 2199023255552
mediactl apikey create --tenant <tenant-id> --name "myrobo-backend"     # printed ONCE
# optional burned-in logo:
mediactl tenant set-watermark --id <tenant-id> --file myrobo-logo.png --position top-right
```

Give the API key to MyRobo's backend as an environment variable / secret (`MEDIA_API_KEY`),
never in code, the database dump, or the frontend.

MyRobo backend then registers its webhook once:

```python
hook = client.create_webhook("https://myrobo.uz/api/media-webhook",
                             ["video.partial_ready", "video.ready", "video.failed", "video.deleted"])
# store hook["secret"] as MEDIA_WEBHOOK_SECRET — it is shown only once
```

## 2. Data model on the MyRobo side

Add to the lesson table `media_video_id` (uuid, nullable), and a small table with the latest
known status per media video (`media_videos(video_id, status, failure_reason)`); a lesson is
available when its video's status is `partial_ready` or `ready` (see the view in
`webhook_handler.py`). Keying status by video id means events that arrive before the lesson link
is saved (e.g. during migration) are not lost. Playback URLs are generated per view and never
stored.

## 3. Teacher uploads a lesson video

1. Teacher opens "upload video" for lesson 42. Browser → MyRobo backend
   `POST /lms/api/lessons/42/video-upload` (teacher session, CSRF-protected).
2. Backend checks the teacher owns the lesson, then:
   ```python
   created = client.create_video(title=lesson.title, size_bytes=file_size_from_browser)
   lesson.media_video_id = created["video"]["id"]; lesson.media_video_status = "uploading"
   return {"video_id": created["video"]["id"],
           "upload_url": created["upload"]["url"],
           "upload_token": created["upload"]["token"]}   # valid 24h, only for this video
   ```
3. `teacher_upload.html` uploads with tus-js-client using that token. Uploads resume after
   network drops and page reloads (fingerprint stored in localStorage).
4. Limits enforced by media-service: tenant max file size, max duration, storage quota. A
   rejected upload returns 413/403 to the browser — show the message.

## 4. Lesson becomes available (webhook)

`webhook_handler.py` shows the logic: verify `X-Signature` over the **raw** body, dedupe by
`X-Webhook-ID`, then:

- `video.partial_ready` → lesson available (360p is ready; higher qualities follow)
- `video.ready` → all qualities ready
- `video.failed` → mark failed, tell the teacher (`failure_reason`)
- `video.deleted` → hide

Events can arrive out of order and more than once. If MyRobo misses events (outage longer than
the retry window ≈1.5 days), `GET /v1/videos/{id}` is the source of truth.

## 5. Student watches

On every lesson page view, for an enrolled student only:

```python
play = client.playback(lesson.media_video_id, viewer_id=f"student-{student.id}", ttl_seconds=4*3600)
render("lesson.html", embed_url=play["embed_url"])   # see student_lesson.html
```

- `viewer_id` is displayed as a moving watermark — use an opaque id, **not** name/phone/e-mail.
- Do not cache `embed_url` across students or longer than its TTL.
- Include `https://<media-host>/embed/assets/embed-sdk.js` on the lesson page (iPhone fullscreen
  with watermark).
- The embed only loads inside pages on `myrobo.uz` / `*.myrobo.uz` (CSP `frame-ancestors`).

## 6. Migrating existing videos

```sh
cat > lessons.csv <<CSV
lesson_id,title,path
101,Kirish,/srv/myrobo/videos/101.mp4
102,Sensorlar,/srv/myrobo/videos/102.mp4
CSV
MEDIA_BASE_URL=https://media.example.com MEDIA_API_KEY=msk_... \
  python3 migrate_existing.py --csv lessons.csv --state state.json --out mapping.csv
```

Safe to stop and re-run at any time: finished lessons are skipped, interrupted uploads resume
from the last confirmed byte. Import `mapping.csv` into `lessons.media_video_id`; the webhook
handler then opens each lesson when its video is ready. Keep old files until every lesson
shows `ready`.

## Security checklist for the MyRobo side

- [ ] `MEDIA_API_KEY` and `MEDIA_WEBHOOK_SECRET` only in server-side secrets.
- [ ] Playback URLs only issued to users enrolled in the course; upload tokens only to the
      lesson's teacher.
- [ ] Webhook endpoint verifies the signature and timestamp before doing anything.
- [ ] `viewer_id` contains no personal data.
