"""Phase 19 screenshots (docs/admin-screenshots/v4/) with design checks, one browser per run,
against the isolated stack:

  for b in chrome firefox webkit; do
    BROWSERS=$b MBPS=8 SEED_SQL=e2e/v4_seed.sql SEED_CMD="PREVIEW_HLS=all python3 e2e/preview_media.py" \\
      e2e/run_admin_stack.sh e2e/oqim_shots.py
  done

(one browser per stack: e2e/v4_seed.sql names the tenant "Demo akademiya", as in the mockups;
MBPS=8 slows the link so that the upload queue is caught with a video on its way).
Every page in the Oqim design as the tenant admin (the platform pages as the platform admin) in
each browser: desktop 1440×920 (the mockups' size; the video page 1440×1180, as its mockup) and
phone 390×844 (2x), light and dark. Files in E2E_SHOTS: <browser>-<scene>-<device>[-<scheme>].png
(the sign-in pages are always dark).

Checks on every shot: no sideways scroll; every image on screen loaded; every control has an
accessible name; WCAG AA contrast (4.5:1, large text 3:1) for every text on screen, its colour
and background composited through the translucent layers down to the page, where each of the
background glows' colours counts as a possible background (the worst one decides), and through
each colour stop of a gradient. Texts over a picture are left out. Chrome also: no layout shift
while a page loads (the fallback faces carry the web fonts' metrics). No console errors.
"""

import json
import os
import re
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record
from finder_e2e import BASE, BROWSER, PASSWORD, SHOT_CSP, wait_js
from v3_preview_shots import gallery_ready, prefs, serve_media, visible_images_loaded

SHOTS = os.environ.get("E2E_SHOTS", "")
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs", "01-Kirish")
BIG = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs", "katta-video.mp4")  # 20 MB
USERS = {"admin": "dilnoza@example.uz", "editor": "bekzod@example.uz", "platform": os.environ["ADMIN_EMAIL"]}  # e2e/v4_seed.sql
CLIENT_IP = {"X-Real-IP": {"chrome": "198.51.100.31", "firefox": "198.51.100.32", "webkit": "198.51.100.33"}[BROWSER]}
DEVICES = {
    "desktop": {"viewport": {"width": 1440, "height": 920}},
    "phone": {"viewport": {"width": 390, "height": 844}, "device_scale_factor": 2, "is_mobile": BROWSER != "firefox", "has_touch": True},
}
HLS = re.compile(r"^https://[^/]+/hls/")
NO_VIDEO = "00000000-0000-4000-8000-000000000000"
results = {"browser": BROWSER, "shots": [], "checks": {}, "errors": []}


def check(name, ok, detail=""):
    record(results, name, ok, str(detail)[:400])
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {str(detail)[:300] if not ok else ''}", file=sys.stderr, flush=True)


# ---- what every shot is checked for ---------------------------------------------------------

AUDIT = r"""() => {
  const out = {};
  out.overflow = document.documentElement.scrollWidth - window.innerWidth;
  // checkVisibility: a closed <details> keeps laying out its content (content-visibility: hidden),
  // so the box alone would count a closed popover's form as on screen
  const onScreen = el => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth && (!el.checkVisibility || el.checkVisibility()); };
  out.broken = [...document.images].filter(i => onScreen(i) && (!i.complete || i.naturalWidth === 0)).map(i => i.src.slice(0, 120));
  const shownText = el => [el, ...el.querySelectorAll('*')].some(n => getComputedStyle(n).display !== 'none' &&
    [...n.childNodes].some(c => c.nodeType === 3 && c.textContent.trim()));
  out.unlabelled = [...document.querySelectorAll('button, a[href], summary, input:not([type=hidden]), select, textarea')].filter(el => {
    if (!onScreen(el)) return false;
    if (el.matches('input, select, textarea')) return !(el.labels && el.labels.length) && !el.getAttribute('aria-label') && !el.getAttribute('aria-labelledby') && !el.title;
    return !(el.getAttribute('aria-label') || el.getAttribute('aria-labelledby') || el.getAttribute('title') || shownText(el));
  }).map(el => el.outerHTML.slice(0, 100));

  // contrast
  const parse = s => {
    let m = s.match(/rgba?\(([^)]+)\)/);
    if (m) { const p = m[1].split(/[ ,\/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; }
    m = s.match(/color\(srgb ([^)]+)\)/);
    if (m) { const p = m[1].split(/[ \/]+/).filter(Boolean).map(Number); return [p[0] * 255, p[1] * 255, p[2] * 255, p.length > 3 ? p[3] : 1]; }
    return null;
  };
  const colorsIn = s => (s.match(/rgba?\([^)]*\)|color\(srgb [^)]*\)/g) || []).map(parse).filter(Boolean);
  const over = (t, b) => { const a = t[3] + b[3] * (1 - t[3]); return a ? [0, 1, 2].map(i => (t[i] * t[3] + b[i] * b[3] * (1 - t[3])) / a).concat([a]) : [0, 0, 0, 0]; };
  const lum = c => { const f = v => { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const ratio = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  // the page: its background colour, and that colour under each glow colour at full strength
  const rootBg = [document.body, document.documentElement].map(e => parse(getComputedStyle(e).backgroundColor)).find(c => c && c[3] >= 1) || [255, 255, 255, 1];
  const page = [rootBg].concat(colorsIn(getComputedStyle(document.body, '::before').backgroundImage).filter(c => c[3] > 0).map(c => over(c, rootBg)));
  const behind = el => { // candidate backgrounds right behind el's text; null over a picture
    const layers = [];
    let base = page;
    for (let e = el; e && e !== document.body && e !== document.documentElement; e = e.parentElement) {
      const cs = getComputedStyle(e), bg = parse(cs.backgroundColor), img = cs.backgroundImage;
      if (img && img !== 'none') {
        if (img.includes('url(')) return null;
        const stops = colorsIn(img);
        layers.push(stops.map(c => bg && bg[3] > 0 ? over(c, bg) : c));
        if (bg && bg[3] >= 1) { base = null; break; }
      } else if (bg && bg[3] > 0) {
        layers.push([bg]);
        if (bg[3] >= 1) { base = null; break; }
      }
      if (e.tagName === 'VIDEO' || e.tagName === 'IMG') return null;
    }
    let acc = base || [[0, 0, 0, 0]];
    for (let i = layers.length - 1; i >= 0; i--) {
      const next = [];
      for (const a of acc) for (const c of layers[i]) next.push(a[3] ? over(c, a) : c);
      acc = next.slice(0, 200);
    }
    return acc.filter(c => c[3] > 0.99);
  };
  const faded = el => { for (let e = el; e; e = e.parentElement) if (parseFloat(getComputedStyle(e).opacity) < 1) return true; return false; };
  const texts = [];
  const low = [];
  for (const el of document.body.querySelectorAll('*')) {
    if (![...el.childNodes].some(c => c.nodeType === 3 && c.textContent.trim())) continue;
    if (!onScreen(el) || el.closest('[hidden], .sr-only, .wm, option, script, style, noscript, svg') || faded(el)) continue;
    if (el.closest(':disabled, [aria-disabled="true"]')) continue; // inactive controls are exempt
    const cs = getComputedStyle(el);
    if (cs.visibility !== 'visible') continue;
    const bgs = behind(el);
    const fg = parse(cs.color);
    if (!bgs || !bgs.length || !fg) continue;
    const size = parseFloat(cs.fontSize), large = size >= 24 || (size >= 18.66 && parseInt(cs.fontWeight, 10) >= 700);
    const r = Math.min(...bgs.map(b => ratio(over(fg, b), b)));
    texts.push(r);
    if (r < (large ? 3 : 4.5)) low.push(`${(el.className || el.tagName).toString().slice(0, 30)} "${el.textContent.trim().slice(0, 24)}" ${r.toFixed(2)}`);
  }
  out.texts = texts.length;
  out.min = texts.length ? Math.round(Math.min(...texts) * 100) / 100 : 0;
  out.low = low;
  return out;
}"""

CLS = """() => new Promise(resolve => {
  let sum = 0;
  new PerformanceObserver(l => { for (const e of l.getEntries()) if (!e.hadRecentInput) sum += e.value; })
    .observe({ type: 'layout-shift', buffered: true });
  setTimeout(() => resolve(Math.round(sum * 10000) / 10000), 100);
})"""


def settle(page):
    page.wait_for_load_state("load")
    page.evaluate("document.fonts.ready.then(() => true)")
    visible_images_loaded(page)
    page.mouse.move(2, 2)
    time.sleep(0.35)  # transitions (hover, theme) end


def shoot(page, scene, device, scheme):
    name = f"{BROWSER}-{scene}-{device}" + (f"-{scheme}" if scheme else "")
    a = page.evaluate(AUDIT)
    label = f"{scene} {device}" + (f" {scheme}" if scheme else "")
    check(f"{label}: no sideways scroll", a["overflow"] <= 1, f"{a['overflow']} px")
    check(f"{label}: images on screen loaded", not a["broken"], a["broken"])
    check(f"{label}: controls have a name", not a["unlabelled"], a["unlabelled"])
    check(f"{label}: AA contrast ({a['texts']} texts, min {a['min']})", not a["low"] and a["texts"] >= 3, a["low"][:6])
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, name + ".png"), caret="initial")
        results["shots"].append(name + ".png")


# ---- scenes ---------------------------------------------------------------------------------

def set_prefs(page, obj):
    """The view preferences, posted from a page of the panel (prefs reads its CSRF token)."""
    if not page.url.startswith(BASE + "/admin") or "/admin/login" in page.url:
        page.goto(BASE + "/admin/")
    prefs(page, obj)


def find_href(page, path, sel, text=None):
    page.goto(BASE + path)
    loc = page.locator(sel, has_text=text) if text else page.locator(sel)
    return loc.first.get_attribute("href")


def folder_id(page, name):
    set_prefs(page, {"view": "list"})
    page.goto(BASE + "/admin/videos")
    return page.get_attribute(f'#finder .fr[data-name="{name}"]', "data-id")


COURSE, LESSON = "Robototexnika kursi", "3-dars. Sensorlar bilan ishlash"


def videos(view):
    def go(page, device, scheme):
        set_prefs(page, {"view": view, "grid_size": "m", "density": "comfortable"})
        page.goto(BASE + "/admin/videos")
        page.wait_for_selector("#finder .fr")
        if view == "gallery":
            if device == "desktop":  # a ready video on the stage (the strip starts with one still uploading)
                page.click(f'#finder .fr[data-name="{TOP_VIDEO}"]')
                wait_js(page, f"(document.querySelector('#gal-stage .gal-title') || {{}}).textContent === {json.dumps(TOP_VIDEO)}", 10)
            gallery_ready(page)
            time.sleep(2)  # Chrome's loading spinner finishes its turn before it hides
        if view == "columns":
            page.evaluate("sessionStorage.clear()")
            page.goto(BASE + "/admin/videos")
            page.click(f'.fcols .fcol .fr[data-name="{COURSE}"]')
            page.wait_for_selector(f'.fcols .fcol[aria-label="{COURSE}"] .fr')
            page.click(f'.fcols .fcol[aria-label="{COURSE}"] .fr[data-name="{LESSON}"]')
            page.wait_for_selector(".fcols .fcol-pv .gal-title")
            wait_js(page, "Array.from(document.querySelectorAll('.fcols img')).every(i => i.complete)")
    return go


TOP_VIDEO = "Chiziq bo'ylab yuruvchi robot"


def menu(page, device, scheme):
    """A ready video's menu in the grid, opened from its "…" button."""
    videos("grid")(page, device, scheme)
    card = page.locator(f'#finder .fr[data-name="{TOP_VIDEO}"]')
    card.hover()
    time.sleep(0.6)  # the card has lifted: a click during the lift is retried with a scroll, which closes the menu
    card.locator(".fr-more").click()
    page.wait_for_selector("#finder-menu:not([hidden])")


def quicklook(page, device, scheme):
    """Space on a selected video in the list: the quick look."""
    set_prefs(page, {"view": "list", "density": "comfortable"})
    page.goto(BASE + "/admin/videos?q=" + LESSON[:7])
    page.wait_for_selector(f'#finder .fr[data-name="{LESSON}"]')
    page.click(f'#finder .fr[data-name="{LESSON}"] .fr-name, #finder .fr[data-name="{LESSON}"]')
    page.keyboard.press("Space")
    wait_js(page, "document.getElementById('finder-ql').open")
    page.wait_for_selector("#finder-ql-body .ql")


def lesson_href(page):
    set_prefs(page, {"view": "list"})
    page.goto(BASE + "/admin/videos?q=" + LESSON[:7])
    return page.get_attribute(f'#finder .fr[data-name="{LESSON}"]', "data-href")


def video(tab=""):
    def go(page, device, scheme):
        page.goto(BASE + lesson_href(page) + (f"?tab={tab}" if tab else ""))
        page.wait_for_selector("#player video")
        wait_js(page, "document.querySelector('#player video').readyState >= 3", 20)
        time.sleep(2)  # Chrome's loading spinner finishes its turn before it hides
        if tab == "embed":
            page.select_option("#tl-ttl", "3600")
            page.click("#tl-form button[value=embed]")
            wait_js(page, "['copied', 'generated'].includes(document.getElementById('tl-form').dataset.state)", 15)
    return go


def path(p):
    def go(page, device, scheme):
        page.goto(BASE + p)
    return go


def via(listing, sel, text=None):
    def go(page, device, scheme):
        page.goto(BASE + find_href(page, listing, sel, text))
    return go


def collapsed(page, device, scheme):
    page.goto(BASE + "/admin/")
    page.click("[data-sidebar-toggle]")
    wait_js(page, "document.body.classList.contains('sb-collapsed')")


def uncollapse(page):
    if page.evaluate("document.body.classList.contains('sb-collapsed')"):
        page.click("[data-sidebar-toggle]")
        wait_js(page, "!document.body.classList.contains('sb-collapsed')")
        time.sleep(0.5)  # the preference is saved


def drawer(page, device, scheme):
    page.goto(BASE + "/admin/")
    page.click("[data-drawer-open]")
    wait_js(page, "document.body.classList.contains('drawer-open')")


# each variant uploads into its own folder: the same names in one folder would ask about duplicates
UPLOAD_INTO = {("desktop", "light"): "Arxiv", ("desktop", "dark"): "3D modellashtirish",
               ("phone", "light"): "Python dasturlash", ("phone", "dark"): "Arduino loyihalari"}


def upload_queue(page, device, scheme):
    """Three short lessons (done), a note (skipped: not a video) and a 20 MB video still on its way
    when the shot is taken (MBPS=8 throttles the stack's link)."""
    page.goto(BASE + "/admin/upload?folder=" + folder_id(page, UPLOAD_INTO[(device, scheme)]))
    page.set_input_files("#file-input", [BIG] + [os.path.join(FIXTURE, n) for n in sorted(os.listdir(FIXTURE))])  # the big one on top
    end = time.time() + 120
    while time.time() < end:
        st = json.loads(page.get_attribute("#upload-app", "data-state") or "{}")
        if st.get("total") and st.get("done", 0) + st.get("skipped", 0) >= st["total"] - 1:
            break
        time.sleep(0.3)
    time.sleep(3)
    if device == "phone":  # the queue is under the drop zone
        page.evaluate("window.scrollTo(0, document.getElementById('queue').getBoundingClientRect().top + scrollY - 72)")  # under the top bar


def upload_widget(page, device, scheme):
    if device == "phone":
        page.click("[data-drawer-open]")
        wait_js(page, "document.body.classList.contains('drawer-open')")
    page.click("a.sb-link[href='/admin/videos']")
    page.wait_for_selector("#finder .fr")
    page.wait_for_selector("#upload-widget:not([hidden])")
    if page.get_attribute("#upload-widget [data-upw=toggle]", "aria-expanded") != "true":
        page.click("#upload-widget [data-upw=toggle]")
    page.wait_for_selector("#upw-panel:not([hidden])")


ALL = [("desktop", "light"), ("desktop", "dark"), ("phone", "light"), ("phone", "dark")]
# the video page's mockup (VideoDetail.dc.html) is 1180 px tall; the others are 920
TALL = {s: {"width": 1440, "height": 1180} for s in ("video", "video-tracks", "video-embed")}
DESK = [("desktop", "light"), ("desktop", "dark")]
PHONE = [("phone", "light"), ("phone", "dark")]
# name, who signs in, how, variants (every browser). The scenes that write (a test link, uploads:
# audit entries, new videos) run last, after every variant of the others, so that each variant's
# overview, audit log and folders show the same seeded data.
SCENES = [
    ("overview", "admin", path("/admin/"), ALL),
    ("videos-list", "admin", videos("list"), ALL),
    ("videos-grid", "admin", videos("grid"), ALL),
    ("videos-columns", "admin", videos("columns"), ALL),
    ("videos-gallery", "admin", videos("gallery"), ALL),
    ("videos-menu", "admin", menu, DESK),
    ("quicklook", "admin", quicklook, DESK),
    ("video", "admin", video(), ALL),
    ("video-tracks", "admin", video("tracks"), ALL),
    ("upload", "admin", path("/admin/upload"), ALL),
    ("users", "admin", path("/admin/users"), ALL),
    ("user", "admin", via("/admin/users", "a.person", "Bekzod"), ALL),
    ("apikeys", "admin", path("/admin/apikeys"), ALL),
    ("webhooks", "admin", path("/admin/webhooks"), ALL),
    ("webhook", "admin", via("/admin/webhooks", "a.wh-card", "staging"), ALL),
    ("audit", "admin", path("/admin/audit"), ALL),
    ("account", "admin", path("/admin/account"), ALL),
    ("not-found", "admin", path(f"/admin/videos/{NO_VIDEO}"), ALL),
    ("sidebar-collapsed", "admin", collapsed, DESK),
    ("drawer", "admin", drawer, PHONE),
    ("overview-platform", "platform", path("/admin/"), ALL),
    ("tenants", "platform", path("/admin/tenants"), ALL),
    ("tenant", "platform", via("/admin/tenants", "a.row-link"), ALL),
]
WRITING_SCENES = [
    ("video-embed", "admin", video("embed"), ALL),
    ("upload-queue", "admin", upload_queue, ALL),
    ("upload-widget", "admin", upload_widget, ALL),
]


def sign_in(br, who):
    ctx = br.new_context(ignore_https_errors=True, locale="uz-UZ", extra_http_headers=CLIENT_IP)
    page = ctx.new_page()
    page.goto(BASE + "/admin/login")
    page.fill("input[name=email]", USERS[who])
    page.fill("input[name=password]", PASSWORD)
    page.click("form[action='/admin/login'] button[type=submit]")
    page.wait_for_url(lambda u: "/admin/login" not in u)
    state = ctx.storage_state()
    ctx.close()
    return state


def context(br, device, scheme, state=None):
    ctx = br.new_context(**DEVICES[device], color_scheme=scheme or "dark", locale="uz-UZ", ignore_https_errors=True,
                         extra_http_headers=CLIENT_IP, storage_state=state)
    ctx.route(HLS, serve_media)
    page = ctx.new_page()
    def on_console(m):
        if m.type != "error" or m.text.startswith(SHOT_CSP):
            return
        if NO_VIDEO in page.url + (m.location or {}).get("url", "") and "404" in m.text:
            return  # the not-found scene's own status (WebKit reports it while page.url is still the last page)
        results["errors"].append(f"{device}-{scheme}: {m.text} ({(m.location or {}).get('url', '')}) @ {page.url}")
    page.on("console", on_console)
    page.on("response", lambda r: r.status >= 400 and NO_VIDEO not in r.url and results["errors"].append(f"{device}-{scheme}: HTTP {r.status} {r.request.method} {r.url} @ {page.url}"))
    page.on("pageerror", lambda e: results["errors"].append(f"{device}-{scheme}: {e} @ {page.url}"))
    page.on("dialog", lambda d: d.accept())
    return ctx, page


def layout_shift(br, state):
    """Chrome: the layout shift of a page load from a cold cache, with the web fonts arriving."""
    for p in ("/admin/login", "/admin/", "/admin/videos", "/admin/users"):
        ctx, page = context(br, "desktop", "light", None if p == "/admin/login" else state)
        page.goto(BASE + p)
        page.wait_for_load_state("load")
        page.evaluate("document.fonts.ready.then(() => true)")
        time.sleep(0.5)
        cls = page.evaluate(CLS)
        check(f"layout shift while {p} loads (cold cache)", cls < 0.01, cls)
        ctx.close()


def signed_out(br):
    for device in ("desktop", "phone"):
        ctx, page = context(br, device, None)
        page.goto(BASE + "/admin/login")
        settle(page)
        shoot(page, "signin", device, None)
        page.fill("input[name=email]", USERS["editor"])  # the editor has 2FA on (e2e/v4_seed.sql)
        page.fill("input[name=password]", PASSWORD)
        page.click("form[action='/admin/login'] button[type=submit]")
        page.wait_for_url("**/admin/login/totp**")
        wait_js(page, "document.activeElement && document.activeElement.id === 'totp-code'", 5)  # autofocus
        page.keyboard.type("1234")
        settle(page)
        shoot(page, "signin-2fa", device, None)
        ctx.close()


def run_scenes(br, states, scenes):
    for device, scheme in ALL:
        pages = {}
        for scene, who, how, variants in scenes:
            if (device, scheme) not in variants:
                continue
            if who not in pages:
                pages[who] = context(br, device, scheme, states[who])
            page = pages[who][1]
            tall = device == "desktop" and scene in TALL
            if tall:
                page.set_viewport_size(TALL[scene])
            try:
                how(page, device, scheme)
                settle(page)
                shoot(page, scene, device, scheme)
            except Exception as e:
                check(f"{scene} {device} {scheme}: no exception", False, repr(e))
            if tall:
                page.set_viewport_size(DEVICES["desktop"]["viewport"])
            if scene == "sidebar-collapsed":
                uncollapse(page)
            if scene == "quicklook":
                page.keyboard.press("Escape")
        for ctx, _ in pages.values():
            ctx.close()


def main():
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        states = {who: sign_in(br, who) for who in ("admin", "platform")}
        try:
            signed_out(br)
        except Exception as e:
            check("signed-out scenes: no exception", False, repr(e))
        if BROWSER == "chrome":
            layout_shift(br, states["admin"])
        run_scenes(br, states, SCENES)
        run_scenes(br, states, WRITING_SCENES)
        br.close()
    check("no console errors", not results["errors"], results["errors"][:6])
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
