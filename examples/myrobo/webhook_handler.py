"""Example LMS-side webhook receiver (WSGI, standard library only).

On `video.partial_ready` / `video.ready` the lesson that owns the video becomes available to
students; on `video.failed` the teacher should be notified. Events are deduplicated by
X-Webhook-ID because delivery is at-least-once, and they may arrive out of order.

    MEDIA_WEBHOOK_SECRET=whsec_... LMS_DB=lms.sqlite3 python3 webhook_handler.py 9999

In the real LMS this is one view/controller; the demo store is SQLite.
"""

import json
import os
import sqlite3
import sys
from wsgiref.simple_server import make_server

from media_client import verify_webhook

SECRET = os.environ.get("MEDIA_WEBHOOK_SECRET", "")
DB = os.environ.get("LMS_DB", "lms.sqlite3")


SCHEMA = """
CREATE TABLE IF NOT EXISTS lessons (id TEXT PRIMARY KEY, course_id TEXT, title TEXT, video_id TEXT UNIQUE);
-- Latest known state per media-service video. Keyed by video id (not lesson) so an event that
-- arrives before the lesson<->video link is saved (e.g. during migration) is not lost.
CREATE TABLE IF NOT EXISTS media_videos (video_id TEXT PRIMARY KEY, status TEXT NOT NULL,
    failure_reason TEXT, updated_at TEXT DEFAULT CURRENT_TIMESTAMP);
CREATE TABLE IF NOT EXISTS processed_events (event_id TEXT PRIMARY KEY, type TEXT, at TEXT DEFAULT CURRENT_TIMESTAMP);
-- A lesson is available to students once its video is playable.
CREATE VIEW IF NOT EXISTS lesson_availability AS
    SELECT l.id, l.course_id, l.title, l.video_id, COALESCE(m.status, 'processing') AS video_status,
           COALESCE(m.status IN ('partial_ready', 'ready'), 0) AS available
    FROM lessons l LEFT JOIN media_videos m ON m.video_id = l.video_id;
"""

# Higher rank wins, so out-of-order delivery never downgrades a video (ready > partial_ready).
RANK = {"partial_ready": 1, "ready": 2, "failed": 3, "deleted": 4}


def db():
    conn = sqlite3.connect(DB, timeout=10)
    conn.executescript(SCHEMA)
    return conn


def handle_event(conn, event):
    video = event.get("data", {}).get("video", {})
    vid, typ = video.get("id"), event["type"]
    status = typ.removeprefix("video.")
    if status not in RANK:
        return  # e.g. webhook.test
    row = conn.execute("SELECT status FROM media_videos WHERE video_id = ?", (vid,)).fetchone()
    if row and RANK.get(row[0], 0) >= RANK[status]:
        return
    conn.execute("INSERT INTO media_videos(video_id, status, failure_reason) VALUES (?, ?, ?) "
                 "ON CONFLICT(video_id) DO UPDATE SET status = excluded.status, "
                 "failure_reason = excluded.failure_reason, updated_at = CURRENT_TIMESTAMP",
                 (vid, status, video.get("failure_reason")))
    if status == "failed":
        print(f"NOTIFY TEACHER: video {vid} failed: {video.get('failure_reason')}", flush=True)


def app(environ, start_response):
    if environ["REQUEST_METHOD"] != "POST" or environ["PATH_INFO"] != "/media-webhook":
        start_response("404 Not Found", [("Content-Type", "text/plain")])
        return [b"not found"]
    length = int(environ.get("CONTENT_LENGTH") or 0)
    if length > 1 << 20:
        start_response("413 Payload Too Large", [("Content-Type", "text/plain")])
        return [b"too large"]
    raw = environ["wsgi.input"].read(length)  # verify the RAW bytes, before json parsing
    if not verify_webhook(SECRET, environ.get("HTTP_X_SIGNATURE"), environ.get("HTTP_X_WEBHOOK_TIMESTAMP"), raw):
        start_response("401 Unauthorized", [("Content-Type", "text/plain")])
        return [b"invalid signature"]
    event = json.loads(raw)
    conn = db()
    try:
        with conn:
            cur = conn.execute("INSERT OR IGNORE INTO processed_events(event_id, type) VALUES (?, ?)", (event["id"], event["type"]))
            if cur.rowcount == 1:  # first time we see this event
                handle_event(conn, event)
        print(f"event {event['type']} {event['id']} processed", flush=True)
    finally:
        conn.close()
    start_response("204 No Content", [])
    return [b""]


if __name__ == "__main__":
    if not SECRET:
        sys.exit("MEDIA_WEBHOOK_SECRET is required")
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 9999
    print(f"listening on :{port}", flush=True)
    make_server("", port, app).serve_forever()
