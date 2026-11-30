"""Browser end-to-end test of the embed player.

Runs real browsers (Playwright): desktop Chrome, desktop Firefox, desktop WebKit (Safari engine),
mobile Chrome (Pixel 7 emulation) and mobile Safari (iPhone 15 emulation on WebKit).

For each browser it:
  1. embeds the player in a page on an ALLOWED origin (https://myrobo.uz, intercepted by
     Playwright so no real site is contacted) and checks that the video actually plays and
     the viewer watermark is visible and moves;
  2. embeds the same URL on a DISALLOWED origin (https://evil.example) and checks that the
     browser refuses to render the frame (CSP frame-ancestors).

The media service is exposed to the browsers as https://media.test (requests are proxied by
Playwright to MEDIA_BASE_URL), so parent page and player are both public HTTPS origins as in
production. Framing http://localhost from a public https page would otherwise be blocked by
Chrome's Local Network Access and WebKit's mixed-content rules, which is not what we test here.

Usage (inside mcr.microsoft.com/playwright/python, with --network host):
  MEDIA_BASE_URL=http://localhost:8000 MEDIA_API_KEY=msk_... MEDIA_VIDEO_ID=<ready video> \
      python e2e/player_e2e.py
The tenant's allowed domains must include myrobo.uz.
"""

import json
import os
import sys
import time
import urllib.request

from playwright.sync_api import sync_playwright

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
KEY = os.environ["MEDIA_API_KEY"]
VIDEO = os.environ["MEDIA_VIDEO_ID"]
SHOTS = os.environ.get("E2E_SCREENSHOTS", "")


def playback_token(viewer):
    req = urllib.request.Request(
        f"{BASE}/v1/videos/{VIDEO}/playback-token",
        data=json.dumps({"viewer_id": viewer, "ttl_seconds": 900}).encode(),
        headers={"Authorization": "Bearer " + KEY, "Content-Type": "application/json"},
        method="POST",
    )
    with urllib.request.urlopen(req) as r:
        return json.load(r)


def parent_html(embed_url):
    return (
        "<!doctype html><html><body style='margin:0'>"
        f"<iframe id='f' src='{embed_url}' width='960' height='540' "
        "allow='fullscreen' style='border:0'></iframe></body></html>"
    )


PUBLIC = "https://media.test"


def proxy_to_service(route):
    url = route.request.url.replace(PUBLIC, BASE, 1)
    resp = route.fetch(url=url)
    route.fulfill(response=resp)


def run_case(p, name, launch, ctx_opts):
    browser = launch()
    ctx = browser.new_context(ignore_https_errors=True, **ctx_opts)
    ctx.route(PUBLIC + "/**", proxy_to_service)
    page = ctx.new_page()
    viewer = f"viewer-{name}"
    tok = playback_token(viewer)
    html = parent_html(tok["embed_url"].replace(BASE, PUBLIC, 1))
    page.route("https://myrobo.uz/**", lambda route: route.fulfill(status=200, content_type="text/html", body=html))
    page.route("https://evil.example/**", lambda route: route.fulfill(status=200, content_type="text/html", body=html))
    result = {"browser": name}

    # --- allowed origin: must play -----------------------------------------------------
    page.goto("https://myrobo.uz/lesson/1")
    frame = page.frame_locator("#f")
    frame.locator("#player video").wait_for(state="attached", timeout=15000)
    f = page.frame(url=lambda u: "/embed/" in u)
    # Autoplay policies differ; start muted playback explicitly like a user click would.
    f.evaluate("v => { v.muted = true; return v.play().catch(e => String(e)); }", f.query_selector("#player video"))
    deadline = time.time() + 30
    t = 0.0
    while time.time() < deadline:
        t = f.evaluate("() => document.querySelector('#player video').currentTime")
        if t > 2.0:
            break
        time.sleep(0.5)
    info = f.evaluate(
        """() => { const v = document.querySelector('#player video');
                   const wm = document.querySelector('.wm');
                   const h = window.MSPlayer && window.MSPlayer.hls();
                   return { currentTime: v.currentTime, width: v.videoWidth, height: v.videoHeight,
                            engine: h ? 'hls.js' : 'native',
                            levels: h ? h.levels.map(l => l.height) : [],
                            watermark: wm ? wm.textContent : null,
                            wmPos: wm ? [wm.style.top, wm.style.left] : null,
                            error: document.getElementById('msg').hidden ? null : document.getElementById('msg').textContent }; }"""
    )
    result["allowed"] = info
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, f"{name}-allowed.png"))
    # The watermark moves every 6-12 s.
    time.sleep(13)
    result["allowed"]["wmPosLater"] = f.evaluate(
        "() => { const wm = document.querySelector('.wm'); return [wm.style.top, wm.style.left]; }"
    )

    # --- disallowed origin: frame must be blocked ----------------------------------------
    page2 = ctx.new_page()
    page2.route("https://evil.example/**", lambda route: route.fulfill(status=200, content_type="text/html", body=html))
    page2.goto("https://evil.example/steal")
    time.sleep(4)
    blocked_frame = page2.frame(url=lambda u: "/embed/" in u)
    has_player = False
    if blocked_frame is not None:
        try:
            has_player = blocked_frame.evaluate("() => !!document.querySelector('#player video')")
        except Exception:
            has_player = False
    result["disallowed_player_rendered"] = has_player
    if SHOTS:
        page2.screenshot(path=os.path.join(SHOTS, f"{name}-disallowed.png"))
    browser.close()

    ok = (
        info["currentTime"] > 2.0
        and info["error"] is None
        and info["watermark"] == viewer
        and result["allowed"]["wmPosLater"] != info["wmPos"]
        and not has_player
    )
    result["ok"] = ok
    return result


def main():
    results = []
    with sync_playwright() as p:
        cases = [
            ("desktop-chrome", lambda: p.chromium.launch(channel="chrome"), {"viewport": {"width": 1280, "height": 800}}),
            ("desktop-firefox", lambda: p.firefox.launch(), {"viewport": {"width": 1280, "height": 800}}),
            ("desktop-webkit", lambda: p.webkit.launch(), {"viewport": {"width": 1280, "height": 800}}),
            ("mobile-chrome-pixel7", lambda: p.chromium.launch(channel="chrome"), dict(p.devices["Pixel 7"])),
            ("mobile-safari-iphone15", lambda: p.webkit.launch(), dict(p.devices["iPhone 15"])),
        ]
        only = os.environ.get("E2E_ONLY")
        for name, launch, opts in cases:
            if only and only not in name:
                continue
            try:
                results.append(run_case(p, name, launch, opts))
            except Exception as e:  # report and continue with the other browsers
                results.append({"browser": name, "ok": False, "exception": repr(e)[:500]})
    print(json.dumps(results, indent=2))
    sys.exit(0 if all(r.get("ok") for r in results) else 1)


if __name__ == "__main__":
    main()
