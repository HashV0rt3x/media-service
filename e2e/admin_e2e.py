"""Admin panel end to end (Phase 11; since Phase 19 on the isolated stack and the Oqim pages),
one browser per run, with a transcoding worker:

  python3 -I e2e/make_folder_fixture.py ~/.cache/media-e2e-admin/fixture   # once
  WORKER=1 SEED_SQL=e2e/admin_seed.sql e2e/run_admin_stack.sh e2e/admin_e2e.py

The tenant admin admin-<b>@example.com
1. signs in with the password, turns 2FA on on the Account page like a user who trusts the
   autofocus (after "Yoqish" the code is typed at once with real key events, no click into the
   field, then Enter), signs out from the sidebar and signs in with password and code (the code
   step shows no sidebar); the session cookie is __Host-, HttpOnly, Secure and SameSite=Strict;
2. uploads the fixture's 720p video (Kurs/katta-video.mp4) on the Upload page; the worker
   transcodes it, and its page shows it ready (not partial) with the 360p and 720p renditions,
   the completed transcode job and the ffprobe metadata; the preview plays with the admin
   watermark (the stack has no nginx: /hls/ is answered here from MEDIA_DIR);
3. finds it on the Overview (1 ready) next to the seeded failure (e2e/admin_seed.sql), and the
   status chips on Videos filter the list through htmx, without loading the page;
4. opens every page of the role (one h1 each); English chosen on Account turns the panel
   English; on a phone no page scrolls sideways.
No console errors, no request leaves the panel's origin; a page with the preview player is left
only once no request is in flight (settle_player).
Interrupted and resumed uploads: e2e/upload_manager_e2e.py and e2e/folder_upload_e2e.py.
"""

import json
import os
import re
import sys
import time
import urllib.parse

from playwright.sync_api import TimeoutError as PlaywrightTimeout, sync_playwright

from finder_e2e import BASE, BROWSER, PASSWORD, SHOT_CSP, check, results, wait_js
from oqim_e2e import totp
from v3_preview_shots import serve_media

USER = f"admin-{BROWSER}@example.com"
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs", "katta-video.mp4")
SHOTS = os.environ.get("E2E_SHOTS", "")
WORKER = os.environ.get("E2E_WORKER", "1") == "1"
# Its own client address (the stack trusts X-Real-IP, like nginx sets it): the three sign-ins
# stay out of the per-IP sign-in limit that the other suites and browsers share.
CLIENT_IP = {"X-Real-IP": {"chrome": "198.51.100.21", "firefox": "198.51.100.22", "webkit": "198.51.100.23"}[BROWSER]}
SEEDED_FAILURE = "Buzilgan fayl"
RENDITIONS_H = "Sifatlar (renditions)"
JOBS_H = "Transkodlash ishlari va urinishlar"
PAGES = ["/admin/", "/admin/videos", "/admin/upload", "/admin/users", "/admin/apikeys", "/admin/webhooks", "/admin/audit", "/admin/account"]


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, f"adm-{BROWSER}-{name}.png"), caret="initial")


def path_of(url):
    return urllib.parse.urlparse(url).path


def watch(page, errors, foreign):
    def on_console(m):
        if m.type == "error" and not m.text.startswith(SHOT_CSP):
            errors.append(f"{m.text} @ {page.url}")

    def on_request(r):
        if not (r.url.startswith(BASE + "/") or r.url.startswith(("data:", "blob:"))):
            foreign.append(r.url)

    page.on("console", on_console)
    page.on("pageerror", lambda e: errors.append(f"{e} @ {page.url}"))
    page.on("request", on_request)
    page.on("dialog", lambda d: d.accept())
    return page


def settle_player(page):
    """Wait, before the test leaves a page with the preview player, until no request is in flight.
    WebKit cancels a page's loads as soon as a full navigation starts, while the page still runs;
    hls.js answers a cancelled playlist at once with the other rendition, and WebKit refuses that
    request: "XMLHttpRequest cannot load … due to access control checks.", which Playwright reports
    as a pageerror of the page being left. Nobody sees it, and the panel's own navigation stops
    the player before the swap (admin.js, htmx:beforeSwap)."""
    if page.locator("#player").count():
        page.wait_for_load_state("networkidle")


def password_step(page):
    page.goto(BASE + "/admin/login")
    page.fill("input[name=email]", USER)
    page.fill("input[name=password]", PASSWORD)
    page.click("form[action='/admin/login'] button[type=submit]")


def sign_in(ctx, page):
    password_step(page)
    page.wait_for_url(lambda u: "/admin/login" not in u)
    check("password sign-in (no 2FA yet)", path_of(page.url) == "/admin/", page.url)

    page.goto(BASE + "/admin/account")
    # The user the page invites: "Yoqish", then the code typed at once into the field that has
    # the autofocus, then Enter. Real key events once htmx has settled the page; no click into
    # the field, no fill or insertText. Until d42dd13 the settle (20 ms after the swap) moved the
    # focus from the field to <main> in every browser: the keys went to <main>, Enter did nothing
    # and no message came. (The old step's fill raced the settle instead, and only Chrome's
    # insertText still reached the field: Firefox and WebKit failed now and then.)
    page.evaluate("document.addEventListener('htmx:afterSettle', () => { window.__settled = true; }, { once: true })")
    page.click("form[action='/admin/account/2fa/start'] button")
    secret = re.sub(r"\s+", "", page.text_content("#totp-key"))
    wait_js(page, "window.__settled === true", 10)
    focus = page.evaluate("() => document.activeElement.name || document.activeElement.id || document.activeElement.tagName")
    check("2FA: the code field has the focus once the page has settled", focus == "code", focus)
    code, used = totp(secret)
    page.keyboard.type(code, delay=30)
    page.keyboard.press("Enter")
    try:
        page.wait_for_selector(".flash", timeout=10000)
    except PlaywrightTimeout:
        pass
    ok = page.locator(".flash-ok").count() == 1
    seen = page.evaluate("""() => { const f = document.querySelector("form[action='/admin/account/2fa/confirm'] input[name=code]");
      const m = document.querySelector('.flash'); return { message: m && !m.closest('[hidden]') ? m.textContent.trim() : null,
      field: f ? f.value : null, focus: document.activeElement.name || document.activeElement.id || document.activeElement.tagName }; }""")
    if not check("2FA turned on on Account (code typed at once, Enter)", ok, seen):
        print(json.dumps(results, indent=1))
        sys.exit(1)  # every later step signs in with the code

    page.click("#sidebar form[data-logout] button")
    page.wait_for_url("**/admin/login?msg=ok.logged_out")
    password_step(page)
    page.wait_for_url("**/admin/login/totp**")
    check("2FA step: no sidebar", page.locator("#sidebar").count() == 0)
    while totp(secret)[1] <= used:  # each code works once
        time.sleep(1)
    page.fill("#totp-code", totp(secret)[0])
    page.click("form[action='/admin/login/totp'] button[type=submit]")
    page.wait_for_url(lambda u: "/admin/login" not in u)
    check("sign-in with password and code", path_of(page.url) == "/admin/", page.url)
    c = {c["name"]: c for c in ctx.cookies()}.get("__Host-ms_admin", {})
    flags = {k: c.get(k) for k in ("httpOnly", "secure", "sameSite", "path")}
    check("session cookie: __Host-, HttpOnly, Secure, SameSite=Strict",
          c.get("httpOnly") and c.get("secure") and c.get("sameSite") == "Strict" and c.get("path") == "/", flags)


def upload(page):
    page.goto(BASE + "/admin/upload")
    page.set_input_files("#file-input", FIXTURE)
    end = time.time() + 180
    st = {}
    while time.time() < end:
        st = json.loads(page.get_attribute("#upload-app", "data-state") or "{}")
        if st.get("total") == 1 and st.get("done") == 1:
            break
        page.wait_for_timeout(500)
    link = page.locator("#queue-list li a[href^='/admin/videos/']")
    ok = st.get("done") == 1 and link.count() == 1
    check("Upload page: the 720p video uploads, the row links to its page", ok, st)
    if not ok:
        raise SystemExit("upload did not finish")
    return link.get_attribute("href").rsplit("/", 1)[1]


def video_page(page, vid):
    end = time.time() + 300
    while True:
        page.goto(f"{BASE}/admin/videos/{vid}")
        ready = page.locator(".vd-status .badge-ready").count() == 1 and page.locator(".vd-status .badge:not(.badge-ready)").count() == 0
        if ready or page.locator(".vd-status .badge-failed").count() or time.time() > end:
            break
        page.wait_for_timeout(3000)
    rend = page.locator(f"section.card:has(h2:text-is('{RENDITIONS_H}')) tbody tr")
    names = rend.locator("td.title-cell strong").all_text_contents()
    rend_ready = rend.locator(".badge-ready").count()
    check("video page: ready (not partial) with the 360p and 720p renditions",
          ready and {"360p", "720p"} <= set(names) and rend_ready == len(names), f"status={page.text_content('.vd-status')!r} renditions={names}")
    # The job is completed only after the video is: the worker publishes it, clears its work directory,
    # returns, and then River writes the job's state in a batch. The page may show the moment between.
    jobs = page.locator(f"section.card:has(h2:text-is('{JOBS_H}')) tbody tr .badge-completed")
    end = time.time() + 30
    while not jobs.count() and time.time() < end:
        page.wait_for_timeout(1000)
        page.goto(f"{BASE}/admin/videos/{vid}")
    check("video page: the completed transcode job", jobs.count() >= 1, f"completed={jobs.count()}")
    meta = page.text_content("pre.code") if page.locator("pre.code").count() else ""
    check("video page: ffprobe metadata", "duration_seconds" in meta, meta[:80])

    page.evaluate("() => { const v = document.querySelector('#player video'); v.muted = true; return v.play().catch(String); }")
    end, cur = time.time() + 30, 0
    while time.time() < end:
        cur = page.evaluate("() => document.querySelector('#player video').currentTime")
        if cur > 1.5:
            break
        page.wait_for_timeout(250)
    wm = page.evaluate("() => (document.querySelector('#player .wm') || {}).textContent")
    check("video page: the preview plays with the admin watermark", cur > 1.5 and wm == "admin:" + USER, f"t={cur:.1f} wm={wm}")
    page.evaluate("() => document.querySelector('#player video').pause()")
    shot(page, "video")
    settle_player(page)


def overview_and_filter(page, vid):
    page.goto(BASE + "/admin/")
    stats = " | ".join(page.locator(".stat").all_inner_texts()).replace("\n", " ")
    failure = page.locator(".ov-jobs .jobs li", has_text=SEEDED_FAILURE).count()
    check("Overview: 1 ready video and the seeded failure", "1 tayyor" in stats and failure == 1, stats)

    page.goto(BASE + "/admin/videos")
    page.evaluate("() => { window.e2eMarker = 1; }")  # survives only if the page is not loaded again
    seen = {}
    for status in ("ready", "failed"):
        page.click(f"label.fchip:has(input[name=status][value={status}])")
        wait_js(page, f"location.search.includes('status={status}')")
        wait_js(page, f"[...document.querySelectorAll('#results [data-kind=video]')].every(e => e.dataset.status === '{status}')")
        seen[status] = page.eval_on_selector_all("#results [data-kind=video]", "els => els.map(e => e.dataset.name || e.dataset.id)")
    same_page = page.evaluate("() => window.e2eMarker === 1")
    names = {s: len(v) for s, v in seen.items()}
    check("Videos: the status chips filter through htmx (no page load)",
          same_page and names == {"ready": 1, "failed": 1} and seen["failed"] == [SEEDED_FAILURE], f"{seen} same page={same_page}")


def pages(page, vid):
    bad = []
    for p in PAGES + [f"/admin/videos/{vid}", f"/admin/videos/{vid}?tab=tracks", f"/admin/videos/{vid}?tab=embed"]:
        page.goto(BASE + p)
        if page.locator("main h1").count() != 1:
            bad.append(p)
        settle_player(page)
    check("every page of the tenant admin has one h1", not bad, bad)

    page.goto(BASE + "/admin/account")
    page.click(".lang-switch a[lang=en]")
    page.wait_for_load_state("load")
    en = page.locator("#sidebar a[href='/admin/videos']").inner_text().strip()
    h1 = page.text_content("main h1").strip()
    page.click(".lang-switch a[lang=uz]")
    page.wait_for_load_state("load")
    uz = page.locator("#sidebar a[href='/admin/videos']").inner_text().strip()
    check("English chosen on Account turns the panel English, and back", en == "Videos" and uz == "Videolar", f"{en} / {h1} / {uz}")


def phone(br, ctx, vid, errors, foreign):
    m = br.new_context(viewport={"width": 390, "height": 844}, device_scale_factor=2, is_mobile=BROWSER != "firefox", has_touch=True,
                       ignore_https_errors=True, locale="uz-UZ", extra_http_headers=CLIENT_IP)
    m.route(re.compile(r"^https://[^/]+/hls/"), serve_media)
    m.add_cookies([c for c in ctx.cookies() if c["name"].startswith("__Host-")])
    mp = watch(m.new_page(), errors, foreign)
    wide = {}
    for p in PAGES + [f"/admin/videos/{vid}"]:
        mp.goto(BASE + p)
        mp.wait_for_load_state("load")
        over = mp.evaluate("() => document.documentElement.scrollWidth - window.innerWidth")
        if over > 1:
            wide[p] = over
        settle_player(mp)
    check("phone: no page scrolls sideways", not wide, wide)
    shot(mp, "video-phone")
    m.close()


def main():
    if not WORKER:
        raise SystemExit("admin_e2e needs a worker: WORKER=1 e2e/run_admin_stack.sh e2e/admin_e2e.py")
    errors, foreign = [], []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1440, "height": 920}, ignore_https_errors=True, locale="uz-UZ", extra_http_headers=CLIENT_IP)
        ctx.route(re.compile(r"^https://[^/]+/hls/"), serve_media)
        page = watch(ctx.new_page(), errors, foreign)
        sign_in(ctx, page)
        vid = upload(page)
        video_page(page, vid)
        overview_and_filter(page, vid)
        pages(page, vid)
        phone(br, ctx, vid, errors, foreign)
        check("no console errors", not errors, errors[:5])
        check("no request leaves the panel's origin", not foreign, foreign[:5])
        br.close()
    print(json.dumps(results, indent=1))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
