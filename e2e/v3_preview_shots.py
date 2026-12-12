"""Phase 17 design preview: the Videos page's grid and gallery views in the refreshed style,
desktop and mobile, light and dark. One browser per run, against the isolated stack:

  SEED_SQL=e2e/v3_preview_seed.sql SEED_CMD="python3 e2e/preview_media.py" BROWSERS=chrome \
    e2e/run_admin_stack.sh e2e/v3_preview_shots.py

The stack has no nginx, so signed media URLs (/hls/<token>/<expires>/<video>/...) are answered
here from the stack's media dir (mounted read-only at MEDIA_DIR). Screenshots go to E2E_SHOTS as
v3-<browser>-<view>-<device>-<scheme>.png.
"""

import json
import mimetypes
import os
import re
import sys
import time
import urllib.parse

from playwright.sync_api import sync_playwright

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ["MEDIA_BASE_URL"].rstrip("/")
PASSWORD = os.environ["ADMIN_PASSWORD"]
SHOTS = os.environ.get("E2E_SHOTS", "")
MEDIA = os.environ.get("MEDIA_DIR", "/media")
USER = f"admin-{BROWSER}@example.com"
SHOT_CSP = "Refused to apply a stylesheet because its hash"  # WebKit: logged by every Playwright screenshot
results = {"browser": BROWSER, "shots": [], "errors": [], "checks": {}}
TYPES = {".m3u8": "application/vnd.apple.mpegurl", ".m4s": "video/iso.segment", ".mp4": "video/mp4", ".jpg": "image/jpeg", ".vtt": "text/vtt"}


def wait_js(page, expr, timeout=30):
    end = time.time() + timeout
    while time.time() < end:
        v = page.evaluate("() => " + expr)
        if v:
            return v
        time.sleep(0.1)
    raise TimeoutError("timed out waiting for " + expr)


def shot(page, name, full=False):
    if not SHOTS:
        return
    page.mouse.move(0, 0) if "hover" not in name else None
    path = os.path.join(SHOTS, f"v3-{BROWSER}-{name}.png")
    page.screenshot(path=path, caret="initial", full_page=full)
    results["shots"].append(os.path.basename(path))


def serve_media(route):
    parts = urllib.parse.urlparse(route.request.url).path.split("/")  # '', hls, token, expires, video, rest...
    vid, rest = (parts[4], "/".join(parts[5:])) if len(parts) > 5 else ("", "")
    f = os.path.normpath(os.path.join(MEDIA, "videos", vid, rest))
    if not vid or not f.startswith(os.path.join(MEDIA, "videos", vid) + "/") or not os.path.isfile(f):
        route.fulfill(status=404, body="not found")
        return
    ext = os.path.splitext(f)[1]
    route.fulfill(status=200, path=f, content_type=TYPES.get(ext) or mimetypes.guess_type(f)[0] or "application/octet-stream")


def prefs(page, obj):
    st = page.evaluate("""(o) => fetch('/admin/account/prefs', {method: 'POST', credentials: 'same-origin',
        headers: {'Content-Type': 'application/json', 'Accept': 'application/json',
                  'X-CSRF-Token': document.querySelector('meta[name="csrf-token"]').content},
        body: JSON.stringify(o)}).then(r => r.status)""", obj)
    if st not in (200, 204):
        raise RuntimeError(f"prefs {obj}: {st}")


def visible_images_loaded(page):
    wait_js(page, """Array.from(document.querySelectorAll('#finder img, #gal-stage img'))
        .filter(i => { const r = i.getBoundingClientRect(); return r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth; })
        .every(i => i.complete && i.naturalWidth > 0)""")


def open_videos(page, view, folder=""):
    prefs(page, {"view": view})
    url = BASE + "/admin/videos"
    if folder:
        fid = page.evaluate("(n) => { const r = document.querySelector('#finder .fr[data-name=\"' + n + '\"]'); return r && r.dataset.id; }", folder)
        url += "?folder=" + fid
    page.goto(url)
    page.wait_for_selector("#finder .fr")
    visible_images_loaded(page)


def gallery_ready(page):
    page.wait_for_selector("#gal-stage .gal-title")
    if page.query_selector("#gal-stage #player"):
        wait_js(page, "(() => { const v = document.querySelector('#gal-stage video'); return v && v.readyState >= 2; })()", 20)
        try:  # the native controls show a loading ring until there is data to play
            wait_js(page, "document.querySelector('#gal-stage video').readyState >= 3", 5)
        except TimeoutError:
            pass
    visible_images_loaded(page)
    time.sleep(0.4)


def run(br, state, scheme, device):
    mobile = device == "mobile"
    vp = {"width": 390, "height": 844} if mobile else {"width": 1440, "height": 900}
    ctx = br.new_context(viewport=vp, ignore_https_errors=True, locale="uz-UZ", color_scheme=scheme,
                         is_mobile=mobile and BROWSER != "firefox", has_touch=mobile, storage_state=state)
    ctx.route(re.compile(r"^https://[^/]+/hls/"), serve_media)
    page = ctx.new_page()
    page.on("console", lambda m: m.type == "error" and not m.text.startswith(SHOT_CSP) and results["errors"].append(f"{device}-{scheme}: {m.text}"))
    page.on("pageerror", lambda e: results["errors"].append(f"{device}-{scheme}: {e}"))
    page.goto(BASE + "/admin/videos")

    # grid, medium cards: folders (poster mosaics) first, then videos in every state
    prefs(page, {"grid_size": "m"})
    open_videos(page, "grid")
    if not mobile:
        # second-row cards: visible without scrolling (a click or hover scrolls its target into view)
        page.click('#finder .fr[data-name="Arduino bilan tanishuv"] .fcard-thumb')
        page.hover('#finder .fr[data-name="Chiziq bo\'ylab yuruvchi robot"] .fcard-thumb')
        time.sleep(0.4)
        shot(page, f"grid-{device}-{scheme}-hover")
    else:
        shot(page, f"grid-{device}-{scheme}")
    page.evaluate("window.scrollTo(0, 600)")
    time.sleep(0.3)
    visible_images_loaded(page)
    shot(page, f"grid-{device}-{scheme}-scrolled")
    page.evaluate("window.scrollTo(0, 0)")

    if not mobile:
        # the context menu (glass) over the grid
        page.click('#finder .fr[data-name="Robototexnika asoslari"] .fcard-thumb', button="right")
        page.wait_for_selector("#finder-menu:not([hidden])")
        time.sleep(0.3)
        shot(page, f"grid-{device}-{scheme}-menu")
        page.keyboard.press("Escape")
        if scheme == "light":
            for size in ("s", "xl"):
                prefs(page, {"grid_size": size})
                open_videos(page, "grid")
                shot(page, f"grid-{size}-{device}-{scheme}")
            prefs(page, {"grid_size": "m"})
            open_videos(page, "grid", folder="Robototexnika asoslari")
            shot(page, f"grid-folder-{device}-{scheme}")
            page.goto(BASE + "/admin/videos")

    # gallery: the first video on the stage, then a folder
    open_videos(page, "gallery")
    gallery_ready(page)
    shot(page, f"gallery-{device}-{scheme}")
    if not mobile:
        page.click('#finder .fr[data-name="Robototexnika asoslari"] .fcard-thumb')
        page.wait_for_selector("#gal-stage .gal-still .fcard-mosaic")
        visible_images_loaded(page)
        time.sleep(0.3)
        shot(page, f"gallery-folder-{device}-{scheme}")
        page.click('#finder .fr[data-name="Bluetooth orqali boshqarish"] .fcard-thumb')
        page.wait_for_selector('#gal-stage .gal-title:text("Bluetooth orqali boshqarish")')
        time.sleep(0.3)
        shot(page, f"gallery-processing-{device}-{scheme}")
    else:
        page.evaluate("window.scrollTo(0, document.body.scrollHeight)")
        time.sleep(0.3)
        visible_images_loaded(page)
        shot(page, f"gallery-{device}-{scheme}-strip")
    if device == "desktop" and scheme == "light":
        leave_player_page(page)
    prefs(page, {"view": "list"})
    ctx.close()


def leave_player_page(page):
    """Regression: a page with a player left through a boosted link (the body is swapped, the
    player detached) must stay responsive (the watermark guard used to loop forever)."""
    href = page.get_attribute('#finder .fr[data-name="Kursga kirish"]', "data-href")
    page.goto(BASE + href)
    page.wait_for_selector("#player video")
    time.sleep(1)
    page.click("a.sb-link[href='/admin/videos']")
    try:
        page.wait_for_selector("#finder .fr", timeout=10000)
        page.click('#finder .fr[data-name="LED matritsa"] .fcard-thumb', timeout=10000)
        ok = True
    except Exception as e:  # a frozen page times out here
        ok = False
        results["errors"].append(f"leave a page with a player: {e!r}"[:300])
    results["checks"]["a page with a player can be left (boosted link)"] = ok


def main():
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1440, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        page = ctx.new_page()
        page.goto(BASE + "/admin/login")
        page.fill("input[name=email]", USER)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/login" not in u)
        state = ctx.storage_state()
        for scheme in ("light", "dark"):
            for device in ("desktop", "mobile"):
                try:
                    run(br, state, scheme, device)
                except Exception as e:
                    results["errors"].append(f"{device}-{scheme}: exception {e!r}"[:500])
        br.close()
    results["ok"] = not results["errors"]
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
