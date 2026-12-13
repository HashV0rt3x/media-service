"""Video page "Test links" e2e, one browser per run, against the isolated stack with a worker:

  python3 -I e2e/make_folder_fixture.py ~/.cache/media-e2e-admin/fixture   # once
  WORKER=1 e2e/run_admin_stack.sh e2e/test_links_e2e.py

The tenant admin uploads the fixture's 720p video (as e2e/admin_e2e.py does) and waits until it
is ready. Then: the box is on the Embed tab only → choose 1 hour → "Copy embed URL": a fresh
token, the expiry (≈ now + 1 h) is shown, the URL is on the clipboard (Chrome) → the embed URL
loads the player and its playlist in a signed-out context; a tampered token is refused → "Copy
HLS URL" with 5 minutes: the link names this video's master playlist and carries the expiry → a
second click gives a different link → every generation is in the audit log.
The stack has no nginx: /hls/ is answered here from MEDIA_DIR. What nginx itself checks in a
link (signature, expiry, link modes) is deploy/nginx/nginx_test.go's.
"""

import json
import os
import re
import sys
import time
from datetime import datetime

from playwright.sync_api import sync_playwright

from admin_e2e import CLIENT_IP, USER, WORKER, upload
from finder_e2e import BASE, BROWSER, PASSWORD, SHOT_CSP, check, results, wait_js
from v3_preview_shots import serve_media

SHOTS = os.environ.get("E2E_SHOTS", "")
HLS = re.compile(r"^https://[^/]+/hls/")


def generate(page, kind, ttl):
    """Click a copy button and wait for the result; returns (state, url, expires datetime attr)."""
    page.select_option("#tl-ttl", str(ttl))
    page.evaluate("() => { delete document.getElementById('tl-form').dataset.state; }")
    page.click(f"#tl-form button[value={kind}]")
    wait_js(page, "['copied', 'generated', 'error'].includes(document.getElementById('tl-form').dataset.state)"
                  " && !document.getElementById('tl-form').hasAttribute('aria-busy')", timeout=15)
    return (page.get_attribute("#tl-form", "data-state"), page.input_value("#tl-url"),
            page.get_attribute("#tl-exp", "datetime"))


def main():
    if not WORKER:
        raise SystemExit("test_links_e2e needs a worker: WORKER=1 e2e/run_admin_stack.sh e2e/test_links_e2e.py")
    errors = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        browser = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = browser.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ", extra_http_headers=CLIENT_IP)
        ctx.route(HLS, serve_media)
        if BROWSER == "chrome":
            ctx.grant_permissions(["clipboard-read", "clipboard-write"], origin=BASE)
        page = ctx.new_page()
        shooting = {"on": False, "artifacts": 0}

        def on_console(m):
            if m.type != "error":
                return
            if shooting["on"] and m.text.startswith(SHOT_CSP):
                shooting["artifacts"] += 1  # WebKit: the screenshot tool's own <style>, not the app's
                return
            errors.append(f"{m.text} @ {page.url}")
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(str(e)))

        page.goto(f"{BASE}/admin/login")
        page.fill("input[name=email]", USER)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/login" not in u)

        vid = upload(page)
        end = time.time() + 300
        while True:
            page.goto(f"{BASE}/admin/videos/{vid}")
            ready = page.locator(".vd-status .badge-ready").count() == 1 and page.locator(".vd-status .badge:not(.badge-ready)").count() == 0
            if ready or page.locator(".vd-status .badge-failed").count() or time.time() > end:
                break
            page.wait_for_timeout(3000)
        check("the uploaded video is ready", ready, page.text_content(".vd-status"))
        check("no test links box on the overview tab", page.locator("#test-links").count() == 0)
        page.click("#tab-embed")  # the box lives on the Embed tab (Phase 19)
        page.wait_for_url(f"**/admin/videos/{vid}?tab=embed")
        check("test links box on the Embed tab of a ready video", page.locator("#test-links").count() == 1)
        check("5 min / 1 h / 24 h only", page.locator("#tl-ttl option").evaluate_all("os => os.map(o => o.value)") == ["300", "3600", "86400"])
        check("result hidden before the first click", page.locator("#tl-result").is_hidden())

        # ---- embed URL, 1 hour -------------------------------------------------------------
        t0 = time.time()
        state, embed, exp = generate(page, "embed", 3600)
        check("embed: generated and copied", state == "copied", f"state={state} status={page.text_content('#tl-status')!r}")
        check("embed: URL shape", re.fullmatch(rf"https?://[^/]+/embed/{vid}\?token=met\.[A-Za-z0-9_.-]+", embed or "") is not None, embed)
        exp_ts = datetime.fromisoformat(exp.replace("Z", "+00:00")).timestamp() if exp else 0
        check("embed: expiry shown ≈ now + 1 h", abs(exp_ts - (t0 + 3600)) < 120 and page.text_content("#tl-exp").strip() != "",
              f"{exp} / {page.text_content('#tl-exp')!r}")
        if BROWSER == "chrome":
            clip = page.evaluate("() => navigator.clipboard.readText()")
            check("embed: clipboard holds the URL", clip == embed, clip[:80])
        if SHOTS:
            shooting["on"] = True
            page.locator("#test-links").screenshot(path=os.path.join(SHOTS, f"test-links-{BROWSER}.png"))
            page.wait_for_timeout(300)
            shooting["on"] = False

        # the embed link works for someone who is not signed in
        anon = browser.new_context(ignore_https_errors=True)
        anon.route(HLS, serve_media)
        ap = anon.new_page()
        playlists = []
        ap.on("response", lambda r: "/hls/" in r.url and r.url.endswith(".m3u8") and playlists.append(r.status))
        resp = ap.goto(embed)
        check("embed: page opens signed out", resp is not None and resp.status == 200, str(resp and resp.status))
        try:
            wait_js(ap, "document.querySelector('video') && document.querySelector('video').readyState >= 1", timeout=20)
            loaded = True
        except TimeoutError:
            loaded = False
        check("embed: player loads the video", loaded and playlists and all(s == 200 for s in playlists), f"playlists={playlists}")
        bad = embed[:-3] + ("AAA" if not embed.endswith("AAA") else "BBB")
        r = ap.goto(bad)
        check("embed: tampered token refused", r is not None and r.status == 403, str(r and r.status))
        anon.close()

        # ---- HLS URL, 5 minutes --------------------------------------------------------------
        t0 = time.time()
        state, hls, exp = generate(page, "hls", 300)
        check("hls: generated and copied", state == "copied", f"state={state}")
        m = re.fullmatch(rf"(https?://[^/]+)/hls/([A-Za-z0-9_-]+)/(\d+)/{vid}/master\.m3u8", hls or "")
        check("hls: URL shape", m is not None, hls)
        check("hls: label switches to HLS", "HLS" in page.text_content("#tl-label"))
        exp_ts = datetime.fromisoformat(exp.replace("Z", "+00:00")).timestamp() if exp else 0
        check("hls: expiry ≈ now + 5 min (also in the URL)", abs(exp_ts - (t0 + 300)) < 120 and m and int(m.group(3)) == int(exp_ts), exp)
        got = page.evaluate("(u) => fetch(u).then(r => r.text().then(t => [r.status, t.slice(0, 7)]))", hls)
        check("hls: the link names this video's master playlist", got == [200, "#EXTM3U"], got)

        # ---- fresh every time --------------------------------------------------------------
        _, hls2, _ = generate(page, "hls", 86400)
        check("a new click gives a new link", hls2 and hls2 != hls, hls2)

        page.goto(f"{BASE}/admin/audit?action=video.test_link")
        rows = page.locator("#results tbody tr", has_text=vid).count()
        check("every generation is in the audit log", rows >= 3, f"{rows} rows")

        errs = [e for e in errors if "403" not in e]  # the tampered requests answer 403 by design
        check("no console errors", not errs, "; ".join(errs)[:600] +
              (f" (ignored {shooting['artifacts']} CSP refusals of the screenshot tool's style)" if shooting["artifacts"] else ""))
        browser.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
