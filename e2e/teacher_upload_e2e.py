"""Browser e2e of examples/myrobo/teacher_upload.html (tus-js-client from jsDelivr with SRI).

The script plays the LMS backend (creates the video with the API key) and hands only the
per-video upload token to the page, which is served on https://myrobo.uz (intercepted).
Media-service is exposed as https://media.test (proxied to MEDIA_BASE_URL), so the upload is a
real cross-origin request with CORS preflight.

Env: MEDIA_BASE_URL, MEDIA_API_KEY, UPLOAD_FILE (path inside the container), PAGE_FILE.
Prints JSON: [{browser, video_id, result}]
"""

import json
import os
import sys
import time
import urllib.request

from playwright.sync_api import sync_playwright

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
KEY = os.environ["MEDIA_API_KEY"]
FILE = os.environ["UPLOAD_FILE"]
PAGE = open(os.environ["PAGE_FILE"], encoding="utf-8").read()
PUBLIC = "https://media.test"


def create_video(title):
    req = urllib.request.Request(f"{BASE}/v1/videos", method="POST",
                                 data=json.dumps({"title": title, "size_bytes": os.path.getsize(FILE)}).encode(),
                                 headers={"Authorization": "Bearer " + KEY, "Content-Type": "application/json"})
    with urllib.request.urlopen(req) as r:
        return json.load(r)


def proxy(route):
    try:
        resp = route.fetch(url=route.request.url.replace(PUBLIC, BASE, 1))
        headers = dict(resp.headers)
        # In production PUBLIC_BASE_URL is the public origin; here the service thinks it is
        # MEDIA_BASE_URL, so rewrite the tus Location header like a real public hostname would be.
        if "location" in headers:
            headers["location"] = headers["location"].replace(BASE, PUBLIC, 1)
        route.fulfill(response=resp, headers=headers)
    except Exception:
        try:
            route.abort()
        except Exception:
            pass


def run(p, name, launch, opts, direct=False):
    """direct=True: no Playwright proxy (WebKit drops binary bodies of intercepted requests);
    the page is then served on http://myrobo.uz and uploads go straight to MEDIA_BASE_URL."""
    created = create_video(f"Lesson uploaded from {name}")
    target = BASE if direct else PUBLIC
    info = {"video_id": created["video"]["id"],
            "upload_url": created["upload"]["url"].replace(BASE, target, 1),
            "upload_token": created["upload"]["token"]}
    browser = launch()
    ctx = browser.new_context(ignore_https_errors=True, **opts)
    if not direct:
        ctx.route(PUBLIC + "/**", proxy)
    origin = "http://myrobo.uz" if direct else "https://myrobo.uz"
    ctx.route(origin + "/**", lambda r: r.fulfill(status=200, content_type="text/html", body=PAGE))
    ctx.add_init_script("window.UPLOAD_INFO = " + json.dumps(info) + ";")
    page = ctx.new_page()
    page.goto(origin + "/lms/lessons/104/upload")
    page.wait_for_function("() => window.tus && window.tus.isSupported", timeout=20000)
    page.set_input_files("#file", FILE)
    deadline = time.time() + 120
    result = None
    while time.time() < deadline:
        result = page.evaluate("() => window.UPLOAD_RESULT || null")
        if result:
            break
        time.sleep(0.5)
    status = page.inner_text("#status")
    ctx.unroute_all(behavior="ignoreErrors")
    browser.close()
    return {"browser": name, "video_id": info["video_id"], "result": result, "status_text": status}


def main():
    out = []
    with sync_playwright() as p:
        for name, launch, opts, direct in [
            ("desktop-chrome", lambda: p.chromium.launch(channel="chrome"), {}, False),
            ("mobile-safari-iphone15", lambda: p.webkit.launch(), dict(p.devices["iPhone 15"]), True),
        ]:
            try:
                out.append(run(p, name, launch, opts, direct))
            except Exception as e:
                out.append({"browser": name, "result": None, "exception": repr(e)[:500]})
    print(json.dumps(out, indent=2))
    sys.exit(0 if all(r.get("result") == "ok" for r in out) else 1)


if __name__ == "__main__":
    main()
