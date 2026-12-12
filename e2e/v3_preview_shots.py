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
    contrast(page, f"grid {device} {scheme}")
    if not mobile:
        scrub(page, f"grid-{device}-{scheme}-scrub")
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
    contrast(page, f"gallery {device} {scheme}")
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
    # columns: a folder in the second column, one of its videos in the preview
    page.evaluate("sessionStorage.clear()")
    open_videos(page, "columns")
    page.click('.fcols .fcol .fr[data-name="Robototexnika asoslari"]')
    page.wait_for_selector('.fcols .fcol[aria-label="Robototexnika asoslari"] .fr')
    page.click('.fcols .fcol[aria-label="Robototexnika asoslari"] .fr[data-name="3-dars. Sensorlar"]')
    page.wait_for_selector(".fcols .fcol-pv .gal-title")
    wait_js(page, "Array.from(document.querySelectorAll('.fcols img')).every(i => i.complete)")
    time.sleep(0.4)
    contrast(page, f"columns {device} {scheme}")
    shot(page, f"columns-{device}-{scheme}")
    if not mobile and scheme == "light":
        prefs(page, {"view": "list", "density": "compact"})
        page.goto(BASE + "/admin/videos")
        page.wait_for_selector('#finder[data-density="compact"] .fr')
        visible_images_loaded(page)
        contrast(page, f"list compact {device} {scheme}")
        shot(page, f"list-compact-{device}-{scheme}")
        prefs(page, {"density": "comfortable"})
    if device == "desktop" and scheme == "light":
        leave_player_page(page)
    prefs(page, {"view": "list"})
    ctx.close()


CONTRAST_JS = """(sel) => {
  const parse = s => {
    let m = s.match(/rgba?\\(([^)]+)\\)/);
    if (m) { const p = m[1].split(/[ ,\\/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; }
    m = s.match(/color\\(srgb ([^)]+)\\)/);
    if (m) { const p = m[1].split(/[ \\/]+/).filter(Boolean).map(Number); return [p[0] * 255, p[1] * 255, p[2] * 255, p.length > 3 ? p[3] : 1]; }
    return null;
  };
  const over = (t, b) => { const a = t[3] + b[3] * (1 - t[3]); return a ? [0, 1, 2].map(i => (t[i] * t[3] + b[i] * b[3] * (1 - t[3])) / a).concat([a]) : [0, 0, 0, 0]; };
  const lum = c => { const f = v => { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const ratio = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const bgOf = el => { // backgrounds composited from el up; null when an image or a gradient is behind the text
    const layers = [];
    for (let e = el; e; e = e.parentElement) {
      const cs = getComputedStyle(e);
      if (cs.backgroundImage && cs.backgroundImage !== 'none') return null;
      const c = parse(cs.backgroundColor);
      if (c && c[3] > 0) { layers.push(c); if (c[3] >= 1) break; }
    }
    let acc = [255, 255, 255, 1];
    for (let i = layers.length - 1; i >= 0; i--) acc = over(layers[i], acc);
    return acc;
  };
  const out = [];
  for (const el of document.querySelectorAll(sel)) {
    const r = el.getBoundingClientRect();
    if (!r.width || !r.height || r.bottom < 0 || r.top > innerHeight || !el.textContent.trim() || el.closest('.deleted, [hidden]')) continue;
    const cs = getComputedStyle(el), bg = bgOf(el);
    let fg = parse(cs.color);
    if (!fg || !bg) continue;
    fg = over(fg, bg);
    const size = parseFloat(cs.fontSize), large = size >= 24 || (size >= 18.66 && parseInt(cs.fontWeight, 10) >= 700);
    out.push({ el: (el.className || el.tagName).toString().slice(0, 40) + ' "' + el.textContent.trim().slice(0, 18) + '"', ratio: Math.round(ratio(fg, bg) * 100) / 100, need: large ? 3 : 4.5 });
  }
  return out;
}"""
CONTRAST_SEL = (".fcard-name, .fcard-meta .chip, .fcard-meta .lang-chip, .fcard-dur, .fci-name, .fci-sub, .fci-state, .gal-title, .gal-chips .chip, "
                ".gal-meta dt, .gal-meta dd, .gal-meta .lang-chip, .finder-keys, .finder-status, .fr-link, .fr-sub, .fc-status .badge, "
                ".fcol-empty, .crumbs a, .fsize, .gal-actions .btn")


def contrast(page, label):
    got = page.evaluate(CONTRAST_JS, CONTRAST_SEL)
    low = [g for g in got if g["ratio"] < g["need"]]
    results["checks"][f"contrast {label}: {len(got)} texts, min {min((g['ratio'] for g in got), default=0)}"] = not low and len(got) >= 3  # a phone shows a few cards
    if low:
        results["errors"].append(f"contrast {label}: " + json.dumps(low[:6], ensure_ascii=False))


def scrub(page, name):
    """Hover-preview frames: across a ready video's poster the frame follows the pointer."""
    sel = '#finder .fr[data-name="Kursga kirish"] .fcard-thumb'
    th = page.locator(sel)
    th.scroll_into_view_if_needed()
    time.sleep(0.3)  # the scroll shield is up for 150 ms after a scroll
    box = th.bounding_box()
    pos = []
    for frac in (0.2, 0.8):
        page.mouse.move(box["x"] + box["width"] * frac, box["y"] + box["height"] / 2)
        time.sleep(0.15)
        pos.append(page.evaluate("(s) => { const e = document.querySelector(s + ' .fcard-scrub'); return e ? e.style.backgroundPosition : ''; }", sel))
    loaded = False
    try:
        wait_js(page, "performance.getEntriesByType('resource').some(e => e.name.includes('/sprites/') && e.name.endsWith('/sprite.jpg'))", 10)
        loaded = True
    except TimeoutError:
        pass
    time.sleep(0.3)
    results["checks"][f"{name}: frames follow the pointer"] = bool(pos[0] and pos[1] and pos[0] != pos[1] and loaded)
    results["checks"][f"{name}: positions"] = pos
    shot(page, name + "-hover")
    page.mouse.move(5, 5)
    time.sleep(0.15)
    results["checks"][f"{name}: gone when the pointer leaves"] = page.locator(sel + " .fcard-scrub").count() == 0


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
        page.click('#finder .fr[data-name="LED matritsa"]', timeout=10000)  # any view: the row itself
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
    results["ok"] = not results["errors"] and all(v for k, v in results["checks"].items() if not k.endswith(": positions"))
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
