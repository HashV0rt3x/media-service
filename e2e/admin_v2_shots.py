"""Admin v2 design preview: screenshots of every admin page (desktop + mobile, light + dark), the
palette comparison page /admin/_design and each palette applied to the whole panel.

  ADMIN_EMAIL=… ADMIN_PASSWORD=… [TOTP_EMAIL=… TOTP_PASSWORD=…] E2E_SHOTS=/shots \
  E2E_STATE=/state [E2E_SEED=1] [E2E_DATA=/data] python3 e2e/admin_v2_shots.py

TOTP_EMAIL is a separate throwaway dev account: the script enrols it in 2FA (secret kept in
$E2E_STATE) to capture the second sign-in step. The main admin's account is never changed.
Needs ADMIN_DESIGN_PREVIEW=true on the API.

Checks: theme toggle saved per user, collapsed sidebar remembered, mobile drawer opens/closes,
no horizontal page scroll, no console errors (CSP violations, 404s), every image loads and has
width/height, every 3D icon is shown at most at its source's native size (never upscaled),
icon-only controls have an accessible name, WCAG AA (4.5:1) for the text colour tokens on their
surfaces — page tokens, sidebar, buttons — on every page and in every palette panel.
"""

import base64
import hashlib
import hmac
import json
import os
import re
import struct
import sys
import time

from playwright.sync_api import sync_playwright

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
EMAIL = os.environ["ADMIN_EMAIL"]
PASSWORD = os.environ["ADMIN_PASSWORD"]
TOTP_EMAIL = os.environ.get("TOTP_EMAIL", "")
TOTP_PASSWORD = os.environ.get("TOTP_PASSWORD", "")
SHOTS = os.environ.get("E2E_SHOTS", "/shots")
STATE = os.environ.get("E2E_STATE", "/state")
DATA = os.environ.get("E2E_DATA", "/data")
SEED = os.environ.get("E2E_SEED", "1") == "1"
DESK = {"viewport": {"width": 1440, "height": 900}, "locale": "uz-UZ"}
MOB = {"viewport": {"width": 390, "height": 844}, "device_scale_factor": 2, "is_mobile": True, "has_touch": True, "locale": "uz-UZ"}

results = {"checks": {}}
errors = []


def check(name, ok, detail=""):
    results["checks"][name] = {"ok": bool(ok), "detail": detail}
    print(f"# {'ok  ' if ok else 'FAIL'} {name} {detail}", file=sys.stderr, flush=True)


def watch(page):
    page.on("console", lambda m: m.type == "error" and errors.append(f"{page.url}: {m.text}"))
    page.on("pageerror", lambda e: errors.append(f"{page.url}: {e}"))
    return page


def shot(page, name, full=True):
    os.makedirs(os.path.dirname(os.path.join(SHOTS, name)), exist_ok=True)
    page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=full)


def totp(secret, t=None):
    key = base64.b32decode(secret + "=" * (-len(secret) % 8))
    step = int((t or time.time()) // 30)
    h = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    o = h[-1] & 0x0F
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000), step


def login(page, email, password):
    page.goto(f"{BASE}/admin/login")
    page.fill("input[name=email]", email)
    page.fill("input[name=password]", password)
    page.click("button[type=submit]")
    page.wait_for_load_state()


def theme(page):
    return page.evaluate("() => document.documentElement.getAttribute('data-theme')")


def set_theme(page, want):
    """Uses the real toggle until the stored theme is `want`, then verifies it after a reload."""
    page.goto(f"{BASE}/admin/")
    for _ in range(3):
        if theme(page) == want:
            break
        with page.expect_response(lambda r: r.url.endswith("/admin/account/theme")) as resp:
            page.click(".theme-btn")
        check(f"theme toggle request ({want})", resp.value.status == 204, f"status={resp.value.status}")
        page.reload()
    check(f"theme {want} saved per user (after reload)", theme(page) == want, f"data-theme={theme(page)}")


def set_palette(page, p):
    page.goto(f"{BASE}/admin/_design")
    page.click(f"form[action='/admin/_design/palette'] button[value='{p}']")
    page.wait_for_load_state()


def seed(page):
    page.goto(f"{BASE}/admin/videos")
    if page.locator("table.table tbody tr").count() >= 6:
        return
    page.goto(f"{BASE}/admin/tenants")
    if page.locator("text=Akademiya").count() == 0:
        page.fill("input[name=name]", "Akademiya")
        page.fill("textarea[name=domains]", "akademiya.example.uz")
        page.click("form[action='/admin/tenants'] button[type=submit]")
        page.wait_for_load_state()
    page.goto(f"{BASE}/admin/upload")
    for tenant, title, f in [("Demo", "1-dars. Kirish: robototexnika nima?", "sample_720p.mp4"),
                             ("Demo", "2-dars. Motorlar va sensorlar", "sample_1080p.mp4"),
                             ("Akademiya", "Kirish ma'ruzasi (telefon yozuvi)", "sample_rotated_phone.mov"),
                             ("Akademiya", "Vertikal video: Shorts sinovi", "sample_vertical.mp4"),
                             ("Demo", "3-dars. Arduino bilan birinchi loyiha", "sample_small_noaudio.mp4"),
                             ("Akademiya", "Buzilgan fayl (sinov)", "corrupt.mp4")]:
        page.select_option("select[name=tenant_id]", label=tenant)
        page.fill("input[name=title]", title)
        n = page.locator("#uploads li").count()
        page.set_input_files("#file-input", os.path.join(DATA, f))
        page.wait_for_function(f"() => document.querySelectorAll('#uploads li').length > {n} && "
                               "document.querySelector('#uploads li').dataset.result", timeout=120000)


AUDIT_JS = r"""(rootSel) => {
  const out = {};
  out.overflow = document.documentElement.scrollWidth - window.innerWidth;
  const imgs = [...document.images];
  out.broken = imgs.filter(i => i.complete && i.naturalWidth === 0).map(i => i.src);
  out.unsized = imgs.filter(i => !i.getAttribute('width') || !i.getAttribute('height')).map(i => i.src);
  // a 3D icon must never be drawn bigger than the file the browser picked (no upscaling)
  // (naturalWidth is density-corrected for srcset w-descriptors, so use the file's real size from its name)
  const filePx = i => Number((i.currentSrc.match(/-(\d+)\.webp/) || [0, 0])[1]);
  out.upscaled = imgs.filter(i => i.classList.contains('i3d') && i.complete && filePx(i) &&
    i.getBoundingClientRect().width * devicePixelRatio > filePx(i) + 0.5)
    .map(i => `${i.currentSrc.split('/').pop()} drawn ${i.getBoundingClientRect().width}px @${devicePixelRatio}x`);
  out.filtered = imgs.filter(i => i.classList.contains('i3d') && getComputedStyle(i).filter !== 'none').map(i => i.src);
  out.unlabelled = [...document.querySelectorAll('button, a[href]')].filter(el => {
    const r = el.getBoundingClientRect(); if (!r.width && !r.height) return false;
    return !(el.getAttribute('aria-label') || el.textContent.trim() || el.getAttribute('title'));
  }).map(el => el.outerHTML.slice(0, 80));
  const rgb = s => s.match(/[\d.]+/g).slice(0, 3).map(Number);
  const lum = c => { const a = c.map(v => { v /= 255; return v <= .03928 ? v / 12.92 : Math.pow((v + .055) / 1.055, 2.4); });
    return .2126 * a[0] + .7152 * a[1] + .0722 * a[2]; };
  const ratio = (f, b) => { const L1 = lum(f), L2 = lum(b); return (Math.max(L1, L2) + .05) / (Math.min(L1, L2) + .05); };
  const pairs = [];
  for (const bg of ['--surface', '--surface-2', '--bg'])
    for (const fg of ['--text', '--muted', '--primary', '--danger', '--ok', '--warn', '--info']) pairs.push([fg, bg]);
  pairs.push(['--sb-text', '--sb-bg'], ['--sb-muted', '--sb-bg'], ['--sb-text', '--sb-hover'], ['--sb-active-text', '--sb-active-bg'],
             ['--btn-text', '--btn-solid'], ['--btn-text', '--btn-hover']);
  out.contrast = {};
  const roots = rootSel ? [...document.querySelectorAll(rootSel)] : [document.body];
  for (const root of roots) {
    const tag = rootSel ? `${root.dataset.palette}/${root.dataset.theme} ` : '';
    const probe = document.createElement('span'); root.appendChild(probe);
    const col = v => { probe.style.color = `var(${v})`; return rgb(getComputedStyle(probe).color); };
    for (const [fg, bg] of pairs) out.contrast[tag + fg + ' on ' + bg] = Math.round(ratio(col(fg), col(bg)) * 100) / 100;
    probe.remove();
  }
  return out;
}"""


def audit(page, label, root_sel=None):
    page.evaluate("() => window.scrollTo(0, document.body.scrollHeight)")  # load lazy icons
    page.wait_for_timeout(250)
    page.evaluate("() => window.scrollTo(0, 0)")
    a = page.evaluate(AUDIT_JS, root_sel)
    check(f"{label}: no horizontal scroll", a["overflow"] <= 1, f"overflow={a['overflow']}px")
    check(f"{label}: images load and have width/height", not a["broken"] and not a["unsized"], ", ".join(a["broken"] + a["unsized"])[:200])
    check(f"{label}: 3D icons never upscaled, no filters", not a["upscaled"] and not a["filtered"], "; ".join(a["upscaled"] + a["filtered"])[:200])
    check(f"{label}: controls have an accessible name", not a["unlabelled"], "; ".join(a["unlabelled"])[:200])
    low = {k: v for k, v in a["contrast"].items() if v < 4.5}
    worst = min(a["contrast"], key=a["contrast"].get)
    check(f"{label}: contrast ≥ 4.5:1 ({len(a['contrast'])} pairs, lowest {a['contrast'][worst]} {worst})", not low, json.dumps(low)[:300])


def first_href(page, path, sel):
    page.goto(BASE + path)
    h = page.locator(sel).first.get_attribute("href")
    return h


def main():
    os.makedirs(os.path.join(SHOTS, "palettes"), exist_ok=True)
    with sync_playwright() as p:
        browser = p.chromium.launch(channel="chrome")
        desk = browser.new_context(**DESK)
        page = watch(desk.new_page())
        login(page, EMAIL, PASSWORD)
        check("admin signed in", "/admin/login" not in page.url, page.url)
        if SEED:
            seed(page)
        set_palette(page, "")
        vid = first_href(page, "/admin/videos?status=ready", "a.row-link")
        tid = first_href(page, "/admin/tenants", "a.row-link")
        wid = first_href(page, "/admin/webhooks", "a.row-link")
        pages = [("overview", "/admin/"), ("videos", "/admin/videos"), ("video", vid), ("upload", "/admin/upload"),
                 ("tenants", "/admin/tenants"), ("tenant", tid), ("apikeys", "/admin/apikeys"), ("webhooks", "/admin/webhooks"),
                 ("webhook", wid), ("audit", "/admin/audit"), ("account", "/admin/account"),
                 ("error-404", "/admin/videos/00000000-0000-4000-8000-000000000000"), ("design", "/admin/_design")]
        check("detail pages found", all(x for _, x in pages), json.dumps(pages))

        mob = browser.new_context(**MOB)
        mob.add_cookies([c for c in desk.cookies() if c["name"].startswith("__Host-ms_admin")])
        mpage = watch(mob.new_page())

        # 2FA throwaway account: enrol once, then sign in to reach the TOTP step
        state_file = os.path.join(STATE, "totp_state.json")
        tstate = json.load(open(state_file)) if os.path.exists(state_file) else {}
        if TOTP_EMAIL and not tstate.get("secret"):
            c = browser.new_context(**DESK)
            tp = watch(c.new_page())
            login(tp, TOTP_EMAIL, TOTP_PASSWORD)
            tp.goto(f"{BASE}/admin/account")
            tp.click("form[action='/admin/account/2fa/start'] button")
            secret = re.sub(r"\s+", "", tp.text_content("#totp-key"))
            code, step = totp(secret)
            tp.fill("form[action='/admin/account/2fa/confirm'] input[name=code]", code)
            tp.click("form[action='/admin/account/2fa/confirm'] button")
            tp.wait_for_load_state()
            tstate = {"secret": secret, "last_step": step}
            json.dump(tstate, open(state_file, "w"))
            c.close()
            check("2FA enrolled on the throwaway account", True)

        # signed-out pages: one anonymous page and (with 2FA) one password-only session per viewport,
        # so the per-IP login limiter is not hit
        anon = {}
        for ctx_name, opts in (("desktop", DESK), ("mobile", MOB)):
            ap = watch(browser.new_context(**opts).new_page())
            tp = None
            if tstate.get("secret"):
                tp = watch(browser.new_context(**opts).new_page())
                login(tp, TOTP_EMAIL, TOTP_PASSWORD)
            anon[ctx_name] = (ap, tp)

        for th in ("light", "dark"):
            set_theme(page, th)
            for name, path in pages:
                for ctx_name, pg in (("desktop", page), ("mobile", mpage)):
                    pg.goto(BASE + path)
                    if ctx_name == "mobile":
                        check(f"mobile {th} {name}: theme from the server", theme(pg) == th)
                    audit(pg, f"{ctx_name} {th} {name}", ".pal" if name == "design" else None)
                    shot(pg, f"{ctx_name}-{th}-{name}")
            # signed-out pages follow the browser's colour scheme
            for ctx_name, (ap, tp) in anon.items():
                ap.emulate_media(color_scheme=th)
                ap.goto(f"{BASE}/admin/login")
                audit(ap, f"{ctx_name} {th} login")
                shot(ap, f"{ctx_name}-{th}-login")
                if tp:
                    tp.emulate_media(color_scheme=th)
                    tp.goto(f"{BASE}/admin/login/totp")
                    check(f"{ctx_name} {th}: second step shown", "/admin/login/totp" in tp.url, tp.url)
                    audit(tp, f"{ctx_name} {th} totp")
                    shot(tp, f"{ctx_name}-{th}-totp")
            # mobile drawer
            mpage.goto(f"{BASE}/admin/videos")
            mpage.click(".hamburger")
            mpage.wait_for_timeout(300)
            vis = mpage.evaluate("() => getComputedStyle(document.getElementById('sidebar')).visibility")
            check(f"mobile {th}: drawer opens", vis == "visible" and mpage.get_attribute(".hamburger", "aria-expanded") == "true")
            shot(mpage, f"mobile-{th}-drawer", full=False)
            mpage.keyboard.press("Escape")
            mpage.wait_for_timeout(300)
            check(f"mobile {th}: Escape closes the drawer",
                  mpage.evaluate("() => getComputedStyle(document.getElementById('sidebar')).visibility") == "hidden")

            # palettes: comparison sections + each palette on the real Overview and Videos
            if th == "light":
                # side by side needs room: 1920 px wide, top bar not sticky for element shots
                wide = watch(browser.new_context(viewport={"width": 1920, "height": 1080}, locale="uz-UZ").new_page())
                wide.context.add_cookies([c for c in desk.cookies() if c["name"].startswith("__Host-ms_admin")])
                wide.goto(f"{BASE}/admin/_design")
                audit(wide, "design 1920", ".pal")
                wide.evaluate("() => { document.querySelector('.topbar').style.position = 'static'; }")
                for pal in ("a", "b", "c"):
                    wide.locator(f"#palette-{pal}").screenshot(path=os.path.join(SHOTS, "palettes", f"compare-{pal}.png"))
                shot(wide, "palettes/compare-all")
                wide.context.close()
                mpage.goto(f"{BASE}/admin/_design")
                shot(mpage, "palettes/compare-all-mobile")
            for pal in ("a", "b", "c"):
                set_palette(page, pal)
                for name, path in (("overview", "/admin/"), ("videos", "/admin/videos")):
                    page.goto(BASE + path)
                    audit(page, f"palette {pal} {th} {name}")
                    shot(page, f"palettes/{pal}-{th}-{name}")
            set_palette(page, "")

        page.goto(f"{BASE}/admin/")
        page.click("[data-sidebar-toggle]")
        page.reload()
        check("desktop: collapsed sidebar remembered after reload", page.evaluate("() => document.body.classList.contains('sb-collapsed')"))
        shot(page, "desktop-dark-overview-collapsed", full=False)
        page.click("[data-sidebar-toggle]")
        page.goto(f"{BASE}/admin/videos?q=nothing-matches-this")
        check("videos: empty state shown", page.locator(".empty .i3d").count() == 1)
        shot(page, "desktop-dark-videos-empty", full=False)
        page.goto(f"{BASE}/admin/lang?l=en")
        page.goto(f"{BASE}/admin/")
        shot(page, "desktop-dark-overview-en")
        page.goto(f"{BASE}/admin/lang?l=uz")

        page.goto(f"{BASE}/admin/")
        page.evaluate("""() => fetch('/admin/account/theme', {method: 'POST', credentials: 'same-origin',
            headers: {'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content, 'X-Requested-With': 'fetch',
                      'Content-Type': 'application/x-www-form-urlencoded'}, body: 'theme=system'})""")
        # the 404 page logs its own failed request; everything else counts
        errs = [e for e in errors if "00000000-0000-4000-8000-000000000000" not in e]
        check("no console errors (CSP violations, 404s, script errors)", not errs, "; ".join(errs)[:400])
        browser.close()
    print(json.dumps(results, indent=1))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
