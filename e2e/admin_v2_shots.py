"""Admin v2 design preview: seeds demo content through the admin UI, then screenshots Overview,
Videos and Upload on desktop and mobile in the light and dark theme (Phase 12, design gate).

  ADMIN_EMAIL=… ADMIN_PASSWORD=… E2E_SHOTS=/shots [E2E_SEED=1] [E2E_DATA=/data] \
      python3 e2e/admin_v2_shots.py

Checks along the way: theme toggle is saved per user (survives a reload), collapsed sidebar is
remembered, mobile drawer opens/closes (Escape) and the page never scrolls horizontally, no console
errors (CSP violations, 404s), every image loads, icon-only buttons have an accessible name, and
text colours meet WCAG AA contrast in both themes.
"""

import json
import os
import sys

from playwright.sync_api import sync_playwright

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
EMAIL = os.environ["ADMIN_EMAIL"]
PASSWORD = os.environ["ADMIN_PASSWORD"]
SHOTS = os.environ.get("E2E_SHOTS", "/shots")
DATA = os.environ.get("E2E_DATA", "/data")
SEED = os.environ.get("E2E_SEED", "1") == "1"

results = {"checks": {}}


def check(name, ok, detail=""):
    results["checks"][name] = {"ok": bool(ok), "detail": detail}
    print(f"# {'ok  ' if ok else 'FAIL'} {name} {detail}", file=sys.stderr, flush=True)


def login(page):
    page.goto(f"{BASE}/admin/login")
    page.fill("input[name=email]", EMAIL)
    page.fill("input[name=password]", PASSWORD)
    page.click("button[type=submit]")
    page.wait_for_url(f"{BASE}/admin/**")
    if "/login/totp" in page.url:
        raise SystemExit("this admin has 2FA enabled; use an account without 2FA for screenshots")


def theme(page):
    return page.evaluate("() => document.documentElement.getAttribute('data-theme')")


def set_theme(page, want):
    """Uses the real toggle button until the stored theme is `want`, then verifies it after a reload."""
    page.goto(f"{BASE}/admin/")
    for _ in range(3):
        if theme(page) == want:
            break
        with page.expect_response(lambda r: r.url.endswith("/admin/account/theme")) as resp:
            page.click(".theme-btn")
        check(f"theme toggle request ({want})", resp.value.status == 204, f"status={resp.value.status}")
        page.reload()
    check(f"theme {want} saved per user (after reload)", theme(page) == want, f"data-theme={theme(page)}")


def seed(page):
    page.goto(f"{BASE}/admin/videos")
    if page.locator("table.table tbody tr").count() >= 6:
        print("# seed: data already present", file=sys.stderr)
        return
    # a second tenant
    page.goto(f"{BASE}/admin/tenants")
    if page.locator("text=Akademiya").count() == 0:
        page.fill("input[name=name]", "Akademiya")
        page.fill("textarea[name=domains]", "akademiya.example.uz")
        page.click("form[action='/admin/tenants'] button[type=submit]")
        page.wait_for_load_state()
    uploads = [
        ("Demo", "1-dars. Kirish: robototexnika nima?", "sample_720p.mp4"),
        ("Demo", "2-dars. Motorlar va sensorlar", "sample_1080p.mp4"),
        ("Akademiya", "Kirish ma'ruzasi (telefon yozuvi)", "sample_rotated_phone.mov"),
        ("Akademiya", "Vertikal video: Shorts sinovi", "sample_vertical.mp4"),
        ("Demo", "3-dars. Arduino bilan birinchi loyiha", "sample_small_noaudio.mp4"),
        ("Akademiya", "Buzilgan fayl (sinov)", "corrupt.mp4"),
    ]
    page.goto(f"{BASE}/admin/upload")
    for tenant, title, f in uploads:
        page.select_option("select[name=tenant_id]", label=tenant)
        page.fill("input[name=title]", title)
        n = page.locator("#uploads li").count()
        page.set_input_files("#file-input", os.path.join(DATA, f))
        page.wait_for_function(f"() => document.querySelectorAll('#uploads li').length > {n} && "
                               "document.querySelector('#uploads li').dataset.result", timeout=120000)
    page.fill("input[name=title]", "")
    # wait until nothing is processing any more
    for _ in range(120):
        page.goto(f"{BASE}/admin/videos")
        busy = page.locator(".badge-processing, .badge-uploaded, .badge-uploading").count()
        if busy == 0:
            break
        page.wait_for_timeout(3000)
    check("seed: uploads processed", busy == 0, f"busy={busy}")


AUDIT_JS = """() => {
  const out = {};
  out.overflow = document.documentElement.scrollWidth - window.innerWidth;
  out.brokenImages = [...document.images].filter(i => i.complete && i.naturalWidth === 0).map(i => i.src);
  out.unsizedImages = [...document.images].filter(i => !i.getAttribute('width') || !i.getAttribute('height')).map(i => i.src);
  out.unlabelled = [...document.querySelectorAll('button, a[href]')].filter(el => {
    const r = el.getBoundingClientRect(); if (!r.width && !r.height) return false;
    return !(el.getAttribute('aria-label') || el.textContent.trim() || el.getAttribute('title'));
  }).map(el => el.outerHTML.slice(0, 80));
  // WCAG contrast of the main text tokens on the surfaces they are used on
  const rgb = s => s.match(/[\\d.]+/g).slice(0, 3).map(Number);
  const lum = c => { const a = c.map(v => { v /= 255; return v <= .03928 ? v / 12.92 : Math.pow((v + .055) / 1.055, 2.4); });
    return .2126 * a[0] + .7152 * a[1] + .0722 * a[2]; };
  const ratio = (f, b) => { const L1 = lum(f), L2 = lum(b); return (Math.max(L1, L2) + .05) / (Math.min(L1, L2) + .05); };
  const probe = document.createElement('span'); document.body.appendChild(probe);
  const col = v => { probe.style.color = `var(${v})`; return rgb(getComputedStyle(probe).color); };
  out.contrast = {};
  for (const bg of ['--surface', '--surface-2', '--bg', '--sidebar']) {
    for (const fg of ['--text', '--muted', '--primary', '--danger', '--ok', '--warn', '--info']) {
      out.contrast[fg + ' on ' + bg] = Math.round(ratio(col(fg), col(bg)) * 100) / 100;
    }
  }
  probe.remove();
  return out;
}"""


def audit(page, label):
    page.evaluate("() => window.scrollTo(0, document.body.scrollHeight)")  # load lazy icons
    page.wait_for_timeout(300)
    page.evaluate("() => window.scrollTo(0, 0)")
    a = page.evaluate(AUDIT_JS)
    check(f"{label}: no horizontal scroll", a["overflow"] <= 1, f"overflow={a['overflow']}px")
    check(f"{label}: all images load", not a["brokenImages"], ", ".join(a["brokenImages"])[:200])
    check(f"{label}: images have width/height", not a["unsizedImages"], ", ".join(a["unsizedImages"])[:200])
    check(f"{label}: buttons/links have an accessible name", not a["unlabelled"], "; ".join(a["unlabelled"])[:200])
    low = {k: v for k, v in a["contrast"].items() if v < 4.5}
    check(f"{label}: text contrast ≥ 4.5:1", not low, json.dumps(low))
    return a


def main():
    os.makedirs(SHOTS, exist_ok=True)
    errors = []
    with sync_playwright() as p:
        browser = p.chromium.launch(channel="chrome")
        desk = browser.new_context(viewport={"width": 1440, "height": 900}, locale="uz-UZ")
        page = desk.new_page()
        page.on("console", lambda m: m.type == "error" and errors.append(m.text))
        page.on("pageerror", lambda e: errors.append(str(e)))
        login(page)
        if SEED:
            seed(page)

        pages = [("/admin/", "overview"), ("/admin/videos", "videos"), ("/admin/upload", "upload")]
        mob = browser.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, is_mobile=True,
                                  has_touch=True, locale="uz-UZ")
        mob.add_cookies([c for c in desk.cookies() if c["name"].startswith("__Host-ms_admin")])
        mpage = mob.new_page()
        mpage.on("console", lambda m: m.type == "error" and errors.append(m.text))
        mpage.on("pageerror", lambda e: errors.append(str(e)))

        for th in ("light", "dark"):
            set_theme(page, th)
            for path, name in pages:
                page.goto(BASE + path)
                audit(page, f"desktop {th} {name}")
                page.screenshot(path=os.path.join(SHOTS, f"desktop-{th}-{name}.png"), full_page=True)
                mpage.goto(BASE + path)
                check(f"mobile {th} {name}: theme from the server", theme(mpage) == th)
                audit(mpage, f"mobile {th} {name}")
                mpage.screenshot(path=os.path.join(SHOTS, f"mobile-{th}-{name}.png"), full_page=True)

            # mobile drawer: hamburger opens, current page highlighted, Escape closes
            mpage.goto(f"{BASE}/admin/videos")
            mpage.click(".hamburger")
            mpage.wait_for_timeout(350)
            vis = mpage.evaluate("() => getComputedStyle(document.getElementById('sidebar')).visibility")
            exp = mpage.get_attribute(".hamburger", "aria-expanded")
            check(f"mobile {th}: drawer opens", vis == "visible" and exp == "true", f"visibility={vis} aria-expanded={exp}")
            mpage.screenshot(path=os.path.join(SHOTS, f"mobile-{th}-drawer.png"))
            mpage.keyboard.press("Escape")
            mpage.wait_for_timeout(350)
            vis = mpage.evaluate("() => getComputedStyle(document.getElementById('sidebar')).visibility")
            check(f"mobile {th}: Escape closes the drawer", vis == "hidden", f"visibility={vis}")

        # collapsed sidebar (desktop), remembered across a reload; then expanded again
        page.goto(f"{BASE}/admin/")
        page.click("[data-sidebar-toggle]")
        page.reload()
        collapsed = page.evaluate("() => document.body.classList.contains('sb-collapsed')")
        check("desktop: collapsed sidebar remembered after reload", collapsed)
        page.screenshot(path=os.path.join(SHOTS, "desktop-dark-overview-collapsed.png"))
        page.click("[data-sidebar-toggle]")

        # empty state of the videos list
        page.goto(f"{BASE}/admin/videos?q=nothing-matches-this")
        check("videos: empty state shown", page.locator(".empty .i3d").count() == 1)
        page.screenshot(path=os.path.join(SHOTS, "desktop-dark-videos-empty.png"))

        # English UI
        page.goto(f"{BASE}/admin/lang?l=en")
        page.goto(f"{BASE}/admin/")
        page.screenshot(path=os.path.join(SHOTS, "desktop-dark-overview-en.png"), full_page=True)
        page.goto(f"{BASE}/admin/lang?l=uz")

        # leave the account on the system theme
        page.goto(f"{BASE}/admin/")
        page.evaluate("""() => fetch('/admin/account/theme', {method: 'POST', credentials: 'same-origin',
            headers: {'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content, 'X-Requested-With': 'fetch',
                      'Content-Type': 'application/x-www-form-urlencoded'}, body: 'theme=system'})""")
        check("no console errors (CSP violations, 404s, script errors)", not errors, "; ".join(errors)[:300])
        browser.close()
    print(json.dumps(results, indent=1))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
