"""Browser e2e of the admin UI (/admin) against a running stack. One browser per run.

  ADMIN_EMAIL=… ADMIN_PASSWORD=… E2E_BROWSER=chrome E2E_DATA=/data E2E_SHOTS=/shots \
      python3 e2e/admin_e2e.py

Steps: login (enrols TOTP 2FA on first run, then signs in with password + code), screenshots of
every page, drag-and-drop upload that is interrupted (2nd chunk fails, page reloaded) and then
resumed, small upload processed to ready, video detail with renditions, job attempts and a
playing player preview. State (TOTP secret, last used step) is kept in $E2E_DATA/admin_state.json.
"""

import base64
import hashlib
import hmac
import json
import os
import struct
import sys
import time

from playwright.sync_api import sync_playwright

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
# Use the dev HTTPS listener (https://localhost:8443, certificate from the compose prepare service) for WebKit: unlike Chrome and
# Firefox it refuses Secure/__Host- cookies on http://localhost.
HTTPS = BASE.startswith("https://")
EMAIL = os.environ["ADMIN_EMAIL"]
PASSWORD = os.environ["ADMIN_PASSWORD"]
BROWSER = os.environ.get("E2E_BROWSER", "chrome")
DATA = os.environ.get("E2E_DATA", "/data")
SHOTS = os.environ.get("E2E_SHOTS", "")
STATE = os.path.join(DATA, "admin_state.json")
FULL = os.environ.get("E2E_FULL", "1") == "1"  # screenshots + uploads (else: login + detail only)

results = {"browser": BROWSER, "checks": {}}


def check(name, ok, detail=""):
    results["checks"][name] = {"ok": bool(ok), "detail": detail}
    print(f"# {'ok  ' if ok else 'FAIL'} {name} {detail}", file=sys.stderr, flush=True)


def load_state():
    try:
        with open(STATE) as f:
            return json.load(f)
    except FileNotFoundError:
        return {}


def save_state(s):
    with open(STATE, "w") as f:
        json.dump(s, f)


def totp(secret, t=None):
    key = base64.b32decode(secret + "=" * (-len(secret) % 8))
    step = int((t or time.time()) // 30)
    h = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    o = h[-1] & 0x0F
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000), step


def fresh_code(state):
    # A TOTP step can be used once: wait for a new step if this one was already used.
    code, step = totp(state["secret"])
    while step <= state.get("last_step", 0):
        time.sleep(1)
        code, step = totp(state["secret"])
    state["last_step"] = step
    save_state(state)
    return code


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, f"{name}.png"), full_page=True)


def login(page, state, take_shots=False):
    page.goto(f"{BASE}/admin/login")
    if take_shots:
        shot(page, "01-login")
    page.fill("input[name=email]", EMAIL)
    page.fill("input[name=password]", PASSWORD)
    page.click("main button[type=submit]")
    page.wait_for_load_state("networkidle")
    if "/admin/login/totp" in page.url:
        if take_shots:
            shot(page, "02-login-2fa")
        nav_visible = page.locator("nav.nav").count() > 0
        check("2FA step shows no navigation", not nav_visible)
        page.fill("input[name=code]", fresh_code(state))
        page.click("main button[type=submit]")
        page.wait_for_load_state("networkidle")


def enrol_2fa(page, state):
    page.goto(f"{BASE}/admin/account")
    page.click("form[action='/admin/account/2fa/start'] button")
    secret = page.inner_text("#totp-key").replace(" ", "")
    state["secret"] = secret
    save_state(state)
    page.fill("input[name=code]", fresh_code(state))
    page.click("form[action='/admin/account/2fa/confirm'] button")
    page.wait_for_load_state("networkidle")
    check("2fa enrolled", "ok.2fa_on" in page.url, page.url)


def launch(p):
    if BROWSER == "chrome":
        return p.chromium.launch(channel="chrome")
    return getattr(p, BROWSER).launch()


def main():
    state = load_state()
    with sync_playwright() as p:
        browser = launch(p)
        ctx = browser.new_context(viewport={"width": 1366, "height": 900}, locale="uz-UZ", ignore_https_errors=HTTPS)
        page = ctx.new_page()
        console_errors = []
        page.on("console", lambda m: console_errors.append(m.text) if m.type == "error" else None)

        # ---- login (+2FA) -------------------------------------------------------------------
        if "secret" not in state:
            login(page, state)
            check("password login (no 2FA yet)", page.url.rstrip("/").endswith("/admin"), page.url)
            enrol_2fa(page, state)
            page.click("form[action='/admin/logout'] button")
            page.wait_for_load_state("networkidle")
        login(page, state, take_shots=FULL)
        check("login with password + TOTP", page.url.rstrip("/").endswith("/admin"), page.url)
        cookies = {c["name"]: c for c in ctx.cookies()}
        sc = cookies.get("__Host-ms_admin", {})
        check("session cookie flags", sc.get("httpOnly") and sc.get("secure") and sc.get("sameSite") == "Strict", str({k: sc.get(k) for k in ("httpOnly", "secure", "sameSite")}))

        if FULL:
            # ---- every page ---------------------------------------------------------------------
            shot(page, "03-overview")
            for path, name in [("/admin/tenants", "04-tenants"), ("/admin/apikeys", "06-apikeys"), ("/admin/videos", "07-videos"),
                               ("/admin/webhooks", "10-webhooks"), ("/admin/audit", "12-audit"), ("/admin/account", "13-account")]:
                page.goto(BASE + path)
                check(f"page {path}", page.locator("main h1").count() == 1)
                shot(page, name)
            page.goto(f"{BASE}/admin/tenants")
            page.click("table a >> nth=0")
            page.wait_for_load_state("networkidle")
            shot(page, "05-tenant")
            page.goto(f"{BASE}/admin/webhooks")
            if page.locator("a.wh-card").count():  # Phase 19: endpoints are cards
                page.click("a.wh-card >> nth=0")
                page.wait_for_load_state("networkidle")
                shot(page, "11-webhook-deliveries")
            # htmx live filter (no full reload)
            page.goto(f"{BASE}/admin/videos")
            page.check("input[name=status][value=ready]")  # the status chips (radio buttons)
            page.wait_for_function("() => location.search.includes('status=ready')", timeout=5000)
            rows = page.locator("#results tbody tr").count()
            check("htmx video filter", rows >= 1 and page.locator("#results .badge-ready").count() >= 1, f"rows={rows}")
            # English UI
            page.click("a[href='/admin/lang?l=en']")
            page.wait_for_load_state("networkidle")
            check("english ui", page.locator("nav a", has_text="Videos").count() == 1)
            shot(page, "07b-videos-en")
            page.click("a[href='/admin/lang?l=uz']")

            # ---- upload: interrupted, then resumed after a page reload -------------------------
            page.goto(f"{BASE}/admin/upload")
            page.fill("input[name=title]", f"E2E resume test ({BROWSER})")
            patches = {"n": 0, "blocked": 0}

            def flaky(route):
                if route.request.method == "PATCH":
                    patches["n"] += 1
                    if patches["n"] >= 2:  # first 32 MiB chunk goes through, then the "network" drops
                        patches["blocked"] += 1
                        return route.abort("connectionreset")
                return route.continue_()

            page.route("**/v1/uploads/**", flaky)
            page.set_input_files("#file-input", os.path.join(DATA, "lecture.mp4"))
            page.wait_for_function("() => true")
            deadline = time.time() + 30
            while patches["blocked"] < 2 and time.time() < deadline:
                page.wait_for_timeout(250)
            first_pct = page.locator("#uploads progress").first.get_attribute("value")
            shot(page, "09-upload-interrupted")
            st = page.evaluate("() => Object.keys(localStorage).filter(k => k.startsWith('admin-upload'))"
                               ".map(k => JSON.parse(localStorage.getItem(k)).video_id)")
            page.unroute("**/v1/uploads/**")
            page.reload()
            page.fill("input[name=title]", f"E2E resume test ({BROWSER})")
            page.set_input_files("#file-input", os.path.join(DATA, "lecture.mp4"))
            resumed_text = page.locator("#uploads li .up-head span").first.inner_text()
            page.wait_for_selector("#uploads li[data-result]", timeout=120000)
            li = page.locator("#uploads li").first
            vid = li.get_attribute("data-video-id")
            check("upload interrupted after first chunk", patches["blocked"] >= 2 and first_pct is not None, f"progress before drop={first_pct}%")
            check("upload resumed (same video, no new upload)", li.get_attribute("data-result") == "ok" and st and st[0] == vid,
                  f"status='{resumed_text}' video={vid} saved={st}")
            shot(page, "08-upload")

            # ---- small upload processed to ready ---------------------------------------------
            page.goto(f"{BASE}/admin/upload")
            page.fill("input[name=title]", f"E2E detail test ({BROWSER})")
            page.set_input_files("#file-input", os.path.join(DATA, "sample_720p.mp4"))
            page.wait_for_selector("#uploads li[data-result=ok]", timeout=60000)
            detail_id = page.locator("#uploads li").first.get_attribute("data-video-id")
            state["detail_video"] = detail_id
            save_state(state)

        # ---- video detail -----------------------------------------------------------------------
        vid = state.get("detail_video")
        deadline = time.time() + 180
        while True:
            page.goto(f"{BASE}/admin/videos/{vid}")
            if page.locator(".vd-status .badge-ready").count() and not page.locator(".vd-status .badge", has_text="qisman").count() or time.time() > deadline:
                break
            page.wait_for_timeout(3000)
        renditions = page.locator("section:has(h2:has-text('renditions')) tbody tr, section:has(h2:has-text('Sifatlar')) tbody tr").count()
        jobs = page.locator("section:has(h2:has-text('Transkodlash')) tbody tr").count()
        check("video detail: ready with renditions and job attempts", renditions >= 2 and jobs >= 1, f"renditions={renditions} jobs={jobs}")
        check("video detail: ffprobe metadata", "duration_seconds" in page.inner_text("pre.code"))
        page.evaluate("() => { const v = document.querySelector('#player video'); v.muted = true; return v.play().catch(String); }")
        t0 = time.time()
        cur = 0
        while time.time() - t0 < 20:
            cur = page.evaluate("() => document.querySelector('#player video').currentTime")
            if cur > 1.5:
                break
            page.wait_for_timeout(250)
        wm = page.evaluate("() => (document.querySelector('#player .wm') || {}).textContent")
        check("player preview plays with admin watermark", cur > 1.5 and wm == "admin:" + EMAIL, f"t={cur:.1f} wm={wm}")
        if FULL:
            shot(page, "14-video-detail")

            # ---- mobile layout ---------------------------------------------------------------
            m = browser.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, is_mobile=BROWSER != "firefox", has_touch=True)
            m.add_cookies([c for c in ctx.cookies() if c["name"].startswith("__Host-ms_admin")])
            mp = m.new_page()
            for path, name in [("/admin/", "15-mobile-overview"), ("/admin/videos", "16-mobile-videos"), (f"/admin/videos/{vid}", "17-mobile-video")]:
                mp.goto(BASE + path)
                overflow = mp.evaluate("() => document.documentElement.scrollWidth - window.innerWidth")
                check(f"mobile {path} no horizontal page scroll", overflow <= 1, f"overflow={overflow}px")
                shot(mp, name)
            m.close()

        # The deliberately aborted upload chunks show up as ERR_CONNECTION_RESET; everything else counts.
        errs = [e for e in console_errors if "ERR_CONNECTION_RESET" not in e]
        check("no console errors (CSP violations, 404s, script errors)", not errs, "; ".join(errs)[:300])
        browser.close()
    print(json.dumps(results, indent=1))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
