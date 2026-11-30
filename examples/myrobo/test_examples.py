"""Unit tests for the example code: python3 -m unittest test_examples (from this folder)."""

import hashlib
import hmac
import io
import json
import os
import sqlite3
import tempfile
import time
import unittest

os.environ["MEDIA_WEBHOOK_SECRET"] = "whsec_test"
os.environ["LMS_DB"] = os.path.join(tempfile.mkdtemp(), "lms.sqlite3")

import webhook_handler  # noqa: E402
from media_client import verify_webhook  # noqa: E402


def signed_request(event, secret="whsec_test", ts=None):
    body = json.dumps(event).encode()
    ts = str(ts or int(time.time()))
    sig = "sha256=" + hmac.new(secret.encode(), ts.encode() + b"." + body, hashlib.sha256).hexdigest()
    return {"REQUEST_METHOD": "POST", "PATH_INFO": "/media-webhook", "CONTENT_LENGTH": str(len(body)),
            "wsgi.input": io.BytesIO(body), "HTTP_X_SIGNATURE": sig, "HTTP_X_WEBHOOK_TIMESTAMP": ts}


def call(environ):
    status = {}
    webhook_handler.app(environ, lambda s, h: status.setdefault("s", s))
    return status["s"]


def ev(eid, typ, vid, **video):
    return {"id": eid, "type": typ, "data": {"video": {"id": vid, **video}}}


class HandlerTest(unittest.TestCase):
    def setUp(self):
        conn = webhook_handler.db()
        with conn:
            conn.execute("DELETE FROM lessons")
            conn.execute("DELETE FROM media_videos")
            conn.execute("DELETE FROM processed_events")
            conn.execute("INSERT INTO lessons VALUES ('101', 'c1', 'Kirish', 'v1')")
        conn.close()

    def availability(self):
        conn = sqlite3.connect(os.environ["LMS_DB"])
        try:
            return conn.execute("SELECT video_status, available FROM lesson_availability WHERE id='101'").fetchone()
        finally:
            conn.close()

    def test_bad_signature_rejected(self):
        env = signed_request(ev("e1", "video.ready", "v1"), secret="whsec_wrong")
        self.assertTrue(call(env).startswith("401"))
        self.assertEqual(self.availability(), ("processing", 0))

    def test_stale_timestamp_rejected(self):
        env = signed_request(ev("e1", "video.ready", "v1"), ts=int(time.time()) - 3600)
        self.assertTrue(call(env).startswith("401"))

    def test_out_of_order_and_duplicates(self):
        self.assertTrue(call(signed_request(ev("e2", "video.ready", "v1"))).startswith("204"))
        self.assertEqual(self.availability(), ("ready", 1))
        # late partial_ready must not downgrade; duplicate ready is ignored
        self.assertTrue(call(signed_request(ev("e1", "video.partial_ready", "v1"))).startswith("204"))
        self.assertTrue(call(signed_request(ev("e2", "video.ready", "v1"))).startswith("204"))
        self.assertEqual(self.availability(), ("ready", 1))

    def test_event_before_lesson_link(self):
        call(signed_request(ev("e3", "video.partial_ready", "v9")))
        conn = webhook_handler.db()
        with conn:
            conn.execute("INSERT INTO lessons VALUES ('102', 'c1', 'Sensorlar', 'v9')")
        row = conn.execute("SELECT available FROM lesson_availability WHERE id='102'").fetchone()
        conn.close()
        self.assertEqual(row, (1,))

    def test_failed(self):
        call(signed_request(ev("e4", "video.failed", "v1", failure_reason="not a readable media file")))
        self.assertEqual(self.availability(), ("failed", 0))

    def test_verify_webhook(self):
        ts = str(int(time.time()))
        sig = "sha256=" + hmac.new(b"k", ts.encode() + b".x", hashlib.sha256).hexdigest()
        self.assertTrue(verify_webhook("k", sig, ts, b"x"))
        self.assertFalse(verify_webhook("k", sig, ts, b"y"))
        self.assertFalse(verify_webhook("k", None, ts, b"x"))
        self.assertFalse(verify_webhook("k", sig, "nan", b"x"))


if __name__ == "__main__":
    unittest.main()
