"""Reference client for media-service, as used by an LMS backend (e.g. MyRobo).

Standard library only (Python 3.9+). Copy it into the LMS codebase or use it as a spec.

    client = MediaClient("https://media.example.com", os.environ["MEDIA_API_KEY"])
    video_id = client.upload_file("lesson1.mp4", title="Lesson 1", state=state_dict)
    play = client.playback(video_id, viewer_id="student-42")
    play["embed_url"]  # put into an <iframe>

Security: the API key must only ever live on the LMS server. Browsers get per-video upload
tokens (see create_video) and per-viewer playback URLs, never the key.
"""

import base64
import hashlib
import hmac
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request

__all__ = ["MediaClient", "MediaError", "verify_webhook"]


class MediaError(Exception):
    def __init__(self, status, body):
        super().__init__(f"media-service HTTP {status}: {body[:300]!r}")
        self.status = status
        self.body = body


class MediaClient:
    def __init__(self, base_url, api_key, timeout=60):
        self.base = base_url.rstrip("/")
        self.key = api_key
        self.timeout = timeout

    # ---- low level -----------------------------------------------------------------------
    def _request(self, method, url, body=None, headers=None, auth=None):
        h = {"Authorization": "Bearer " + (auth or self.key)}
        h.update(headers or {})
        data = None
        if body is not None and not isinstance(body, (bytes, bytearray)):
            data = json.dumps(body).encode()
            h["Content-Type"] = "application/json"
        elif body is not None:
            data = bytes(body)
        req = urllib.request.Request(url if url.startswith("http") else self.base + url, data=data, headers=h, method=method)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as r:
                raw = r.read()
                return r.status, r.headers, (json.loads(raw) if raw and r.headers.get_content_type() == "application/json" else None)
        except urllib.error.HTTPError as e:
            raise MediaError(e.code, e.read().decode("utf-8", "replace")) from None

    # ---- videos --------------------------------------------------------------------------
    def create_video(self, title, size_bytes=None):
        """Create a video. Returns {"video": {...}, "upload": {"url", "token", "expires_at", ...}}.
        The upload token may be handed to the teacher's browser (tus-js-client)."""
        body = {"title": title}
        if size_bytes:
            body["size_bytes"] = size_bytes
        return self._request("POST", "/v1/videos", body)[2]

    def get_video(self, video_id):
        return self._request("GET", f"/v1/videos/{video_id}")[2]

    def delete_video(self, video_id):
        self._request("DELETE", f"/v1/videos/{video_id}")

    def playback(self, video_id, viewer_id, ttl_seconds=4 * 3600):
        """Short-lived playback URLs for one viewer. viewer_id is shown as a watermark:
        use an opaque id (e.g. "student-1234"), not a name, e-mail or phone number."""
        return self._request("POST", f"/v1/videos/{video_id}/playback-token",
                             {"viewer_id": viewer_id, "ttl_seconds": ttl_seconds})[2]

    def create_webhook(self, url, events=None):
        """Register a webhook endpoint. The returned "secret" is shown only once: store it."""
        body = {"url": url}
        if events:
            body["events"] = events
        return self._request("POST", "/v1/webhooks", body)[2]

    # ---- resumable upload (tus 1.0) ------------------------------------------------------
    def upload_file(self, path, title, state=None, chunk_size=32 * 1024 * 1024, progress=None, save_state=None):
        """Upload a file, resuming if `state` (a dict persisted by the caller via `save_state`)
        holds a previous attempt. Returns the video id."""
        state = state if state is not None else {}
        size = os.path.getsize(path)
        if not state.get("video_id"):
            created = self.create_video(title, size)
            state.update(video_id=created["video"]["id"], upload_endpoint=created["upload"]["url"])
            if save_state:
                save_state(state)
        upload_url = state.get("upload_url")
        if not upload_url:
            meta = ",".join(k + " " + base64.b64encode(v.encode()).decode() for k, v in
                            (("video_id", state["video_id"]), ("filename", os.path.basename(path))))
            try:
                _, headers, _ = self._request("POST", state["upload_endpoint"], b"", {
                    "Tus-Resumable": "1.0.0", "Upload-Length": str(size), "Upload-Metadata": meta})
                upload_url = urllib.parse.urljoin(state["upload_endpoint"], headers["Location"])
            except MediaError as e:
                if e.status != 409:  # 409 = upload already created by an earlier, interrupted run
                    raise
                upload_url = state["upload_endpoint"].rstrip("/") + "/" + state["video_id"]
            state["upload_url"] = upload_url
            if save_state:
                save_state(state)
        _, headers, _ = self._request("HEAD", upload_url, headers={"Tus-Resumable": "1.0.0"})
        offset = int(headers["Upload-Offset"])
        with open(path, "rb") as f:
            while offset < size:
                f.seek(offset)
                chunk = f.read(chunk_size)
                _, headers, _ = self._request("PATCH", upload_url, chunk, {
                    "Tus-Resumable": "1.0.0", "Upload-Offset": str(offset),
                    "Content-Type": "application/offset+octet-stream"})
                offset = int(headers["Upload-Offset"])
                state["offset"] = offset
                if save_state:
                    save_state(state)
                if progress:
                    progress(offset, size)
        state["done"] = True
        if save_state:
            save_state(state)
        return state["video_id"]


def verify_webhook(secret, signature, timestamp, raw_body, tolerance=300):
    """Verify X-Signature / X-Webhook-Timestamp of a webhook request (raw body bytes)."""
    try:
        ts = int(timestamp)
    except (TypeError, ValueError):
        return False
    if abs(time.time() - ts) > tolerance:
        return False
    mac = hmac.new(secret.encode(), timestamp.encode() + b"." + raw_body, hashlib.sha256)
    return hmac.compare_digest(signature or "", "sha256=" + mac.hexdigest())

