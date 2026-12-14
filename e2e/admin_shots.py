"""Admin v2 screenshots of every page (desktop + mobile, light + dark) with design checks.

  ADMIN_EMAIL=… ADMIN_PASSWORD=… E2E_SHOTS=/shots E2E_FIXTURE=/fixture E2E_STATE=/state \
      python3 e2e/admin_shots.py

ADMIN_* must be a platform admin without 2FA (a temporary dev account). The script invites a
tenant admin, a viewer and a pending user on the "Demo" tenant through the UI, accepts the
invites (password + mandatory 2FA, TOTP secrets kept in $E2E_STATE), uploads a few fixture files
to show the queue, and expects the "Robototexnika kursi" folder from e2e/folder_upload_e2e.py.

Checks on every page: no horizontal scroll, images load and have width/height, 3D icons never
upscaled, controls have an accessible name, WCAG AA (4.5:1) for the text colour tokens, no console
errors (CSP refusals of the screenshot tool's own style in WebKit are not app errors; this runs
Chrome), theme saved per user, drawer and collapsed sidebar.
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

from e2e_results import record

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
EMAIL, PASSWORD = os.environ["ADMIN_EMAIL"], os.environ["ADMIN_PASSWORD"]
SHOTS = os.environ.get("E2E_SHOTS", "/shots")
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs")
STATE = os.path.join(os.environ.get("E2E_STATE", "/state"), "shots_users.json")
DESK = {"viewport": {"width": 1440, "height": 900}, "locale": "uz-UZ"}
MOB = {"viewport": {"width": 390, "height": 844}, "device_scale_factor": 2, "is_mobile": True, "has_touch": True, "locale": "uz-UZ"}
USER_PW = "Demo parol — faqat skrinshotlar uchun!"
# a Demo video with several audio languages and subtitles (Phase 13), e.g. from multilang_e2e.py
ML_VIDEO = os.environ.get("MULTILANG_VIDEO", "")

results = {"checks": {}}
errors = []


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    print(f"# {'ok  ' if ok else 'FAIL'} {name} {detail}", file=sys.stderr, flush=True)


def watch(page):
    page.on("console", lambda m: m.type == "error" and errors.append(f"{page.url}: {m.text}"))
    page.on("pageerror", lambda e: errors.append(f"{page.url}: {e}"))
    return page


def shot(page, name, full=True):
    page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=full)


def totp(secret, t=None):
    key = base64.b32decode(secret + "=" * (-len(secret) % 8))
    step = int((t or time.time()) // 30)
    h = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    o = h[-1] & 0x0F
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000), step


def fresh_code(u):
    code, step = totp(u["secret"])
    while step <= u.get("last_step", 0):
        time.sleep(1)
        code, step = totp(u["secret"])
    u["last_step"] = step
    return code


def login(page, email, password, user=None):
    page.goto(f"{BASE}/admin/login")
    page.fill("input[name=email]", email)
    page.fill("input[name=password]", password)
    page.click("button[type=submit]")
    page.wait_for_load_state()
    if "/admin/login/totp" in page.url and user:
        page.fill("input[name=code]", fresh_code(user))
        page.click("button[type=submit]")
        page.wait_for_load_state()


def theme(page):
    return page.evaluate("() => document.documentElement.getAttribute('data-theme')")


def set_theme(page, want):
    page.goto(f"{BASE}/admin/account")  # Phase 19: System / Light / Dark on the Account page
    if theme(page) != want:
        with page.expect_response(lambda r: r.url.endswith("/admin/account/theme")):
            page.click(f"form[data-theme-form] button[value='{want}']")
        page.reload()
    check(f"theme {want} saved per user", theme(page) == want)


AUDIT_JS = r"""() => {
  const out = {};
  out.overflow = document.documentElement.scrollWidth - window.innerWidth;
  const imgs = [...document.images];
  out.broken = imgs.filter(i => i.complete && i.naturalWidth === 0).map(i => i.src);
  out.unsized = imgs.filter(i => !i.getAttribute('width') || !i.getAttribute('height')).map(i => i.src);
  const filePx = i => Number((i.currentSrc.match(/-(\d+)\.webp/) || [0, 0])[1]);
  out.upscaled = imgs.filter(i => i.classList.contains('i3d') && i.complete && filePx(i) &&
    i.getBoundingClientRect().width * devicePixelRatio > filePx(i) + 0.5).map(i => i.currentSrc);
  // accessible name: aria-label, title, or text that is not display:none (visually hidden is fine)
  const shownText = el => [el, ...el.querySelectorAll('*')].some(n => getComputedStyle(n).display !== 'none' &&
    [...n.childNodes].some(c => c.nodeType === 3 && c.textContent.trim()));
  out.unlabelled = [...document.querySelectorAll('button, a[href], summary')].filter(el => {
    const r = el.getBoundingClientRect(); if (!r.width && !r.height) return false;
    return !(el.getAttribute('aria-label') || el.getAttribute('title') || shownText(el));
  }).map(el => el.outerHTML.slice(0, 80));
  const rgb = s => s.match(/[\d.]+/g).slice(0, 3).map(Number);
  const lum = c => { const a = c.map(v => { v /= 255; return v <= .03928 ? v / 12.92 : Math.pow((v + .055) / 1.055, 2.4); });
    return .2126 * a[0] + .7152 * a[1] + .0722 * a[2]; };
  const ratio = (f, b) => { const L1 = lum(f), L2 = lum(b); return (Math.max(L1, L2) + .05) / (Math.min(L1, L2) + .05); };
  const pairs = [];
  for (const bg of ['--surface', '--surface-2', '--bg'])
    for (const fg of ['--text', '--muted', '--primary', '--danger', '--ok', '--warn', '--info']) pairs.push([fg, bg]);
  pairs.push(['--sb-text', '--sb-bg'], ['--sb-muted', '--sb-bg'], ['--sb-active-text', '--sb-active-bg'], ['--btn-text', '--btn-solid'], ['--btn-text', '--btn-hover']);
  const probe = document.createElement('span'); document.body.appendChild(probe);
  const col = v => { probe.style.color = `var(${v})`; return rgb(getComputedStyle(probe).color); };
  out.contrast = {};
  for (const [fg, bg] of pairs) out.contrast[fg + ' on ' + bg] = Math.round(ratio(col(fg), col(bg)) * 100) / 100;
  probe.remove();
  return out;
}"""


def audit(page, label):
    page.evaluate("() => window.scrollTo(0, document.body.scrollHeight)")  # load lazy icons
    page.wait_for_timeout(200)
    page.evaluate("() => window.scrollTo(0, 0)")
    a = page.evaluate(AUDIT_JS)
    low = {k: v for k, v in a["contrast"].items() if v < 4.5}
    problems = []
    if a["overflow"] > 1:
        problems.append(f"overflow {a['overflow']}px")
    if a["broken"] or a["unsized"]:
        problems.append("images " + ", ".join(a["broken"] + a["unsized"])[:120])
    if a["upscaled"]:
        problems.append("upscaled " + ", ".join(a["upscaled"])[:120])
    if a["unlabelled"]:
        problems.append("unlabelled " + "; ".join(a["unlabelled"])[:160])
    if low:
        problems.append("contrast " + json.dumps(low))
    check(f"{label}: layout, images, labels, contrast (min {min(a['contrast'].values())})", not problems, "; ".join(problems))


def href_id(page, sel):
    h = page.locator(sel).first.get_attribute("href")
    return re.findall(r"[0-9a-f]{8}-[0-9a-f-]{27}", h)[-1]  # folder links carry the tenant id first


def main():
    os.makedirs(SHOTS, exist_ok=True)
    state = json.load(open(STATE)) if os.path.exists(STATE) else {}
    with sync_playwright() as p:
        browser = p.chromium.launch(channel="chrome")
        desk = browser.new_context(**DESK)
        desk.grant_permissions(["clipboard-read", "clipboard-write"], origin=BASE)
        page = watch(desk.new_page())
        login(page, EMAIL, PASSWORD)
        check("platform admin signed in", "/admin/login" not in page.url, page.url)
        page.goto(f"{BASE}/admin/videos")
        tid = page.locator("select[name=tenant] option", has_text="Demo").first.get_attribute("value")
        page.goto(f"{BASE}/admin/videos?tenant={tid}")
        course = href_id(page, ".folder-grid a:has-text('Robototexnika kursi')")
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={course}")
        kurs = href_id(page, ".folder-grid a:has-text('Kurs')")
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={kurs}")
        motors = href_id(page, ".folder-grid a:has-text('02-Motorlar')")
        yakun = href_id(page, ".folder-grid a:has-text('04-Yakun')")
        kirish = href_id(page, ".folder-grid a:has-text('01-Kirish')")
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={motors}")
        vid = href_id(page, "#results a.row-link")
        page.goto(f"{BASE}/admin/tenants")
        tenant_id = href_id(page, f"a.row-link[href$='{tid}']")
        page.goto(f"{BASE}/admin/webhooks")
        hook = href_id(page, "a.wh-card")

        # ---- users: invite through the UI, accept (password + 2FA), one stays pending -------
        def invite(email, role):
            page.goto(f"{BASE}/admin/users")
            page.fill("form[action='/admin/users'] input[name=email]", email)
            page.fill("form[action='/admin/users'] input[name=name]", email.split("@")[0].replace(".", " ").title())
            page.select_option("form[action='/admin/users'] select[name=role]", role)
            page.select_option("form[action='/admin/users'] select[name=tenant_id]", tid)
            page.click("form[action='/admin/users'] button[type=submit]")
            page.wait_for_load_state()
            link = page.text_content("#invite-link")
            return link.split("#", 1)[1]

        for email, role in (("dilnoza.admin@demo.uz", "tenant_admin"), ("malika.viewer@demo.uz", "tenant_viewer")):
            if email in state:
                continue
            tok = invite(email, role)
            c = browser.new_context(**DESK)
            ap = watch(c.new_page())
            ap.goto(f"{BASE}/admin/invite#{tok}")
            if not os.path.exists(os.path.join(SHOTS, "desktop-light-invite.png")):
                shot(ap, "desktop-light-invite")
            ap.fill("input[name=password]", USER_PW)
            ap.fill("input[name=confirm]", USER_PW)
            ap.click("form[action='/admin/invite'] button[type=submit]")
            ap.wait_for_load_state()
            check(f"{email}: invite accepted → 2FA required", "/admin/account" in ap.url, ap.url)
            ap.click("form[action='/admin/account/2fa/start'] button")
            secret = re.sub(r"\s+", "", ap.text_content("#totp-key"))
            code, step = totp(secret)
            ap.fill("form[action='/admin/account/2fa/confirm'] input[name=code]", code)
            ap.click("form[action='/admin/account/2fa/confirm'] button")
            state[email] = {"secret": secret, "last_step": step}
            json.dump(state, open(STATE, "w"))
            c.close()
        if "yangi.xodim@demo.uz" not in state:
            invite("yangi.xodim@demo.uz", "tenant_editor")
            shot(page, "desktop-light-users-invite-link")  # the link dies right below (new link)
            pending = href_id(page, "a.row-link:has-text('Yangi Xodim')")
            page.goto(f"{BASE}/admin/users/{pending}")
            page.click("form[action$='/invite'] button")  # replaces the link shown in the shot
            state["yangi.xodim@demo.uz"] = {"id": pending}
            json.dump(state, open(STATE, "w"))
        pending = state["yangi.xodim@demo.uz"]["id"]

        # ---- a real upload queue (3 videos + 1 skipped) ----------------------------------------
        page.goto(f"{BASE}/admin/upload?tenant={tid}&folder={course}")
        if page.locator("#queue-list li").count() == 0:
            page.set_input_files("#file-input", [os.path.join(FIXTURE, "01-Kirish", n) for n in
                                                 ("1-dars Tanishuv.mp4", "2-dars Xavfsizlik.mp4", "3-dars Asboblar.mov", "izohlar.txt")])
            end = time.time() + 120
            while time.time() < end:  # a re-run meets its own earlier uploads: replace them
                if page.locator("#dup-dialog[open]").count():
                    page.check("#dup-all")
                    page.click("#dup-dialog button[value=replace]")
                if json.loads(page.get_attribute("#upload-app", "data-state") or "{}").get("done") == 3:
                    break
                page.wait_for_timeout(500)
        queue = page.evaluate("() => localStorage.getItem('admin-upload-queue:v1')")

        mob = browser.new_context(**MOB)
        mob.grant_permissions(["clipboard-read", "clipboard-write"], origin=BASE)
        mob.add_cookies([c for c in desk.cookies() if c["name"].startswith("__Host-ms_admin")])
        mpage = watch(mob.new_page())
        mpage.goto(f"{BASE}/admin/")
        mpage.evaluate("(q) => localStorage.setItem('admin-upload-queue:v1', q)", queue)

        pages = [("overview", "/admin/"), ("videos", "/admin/videos"), ("videos-browse", f"/admin/videos?tenant={tid}"),
                 ("folder", f"/admin/videos?tenant={tid}&folder={course}"), ("folder-nested", f"/admin/videos?tenant={tid}&folder={motors}"),
                 ("folder-delete", f"/admin/folders/{yakun}/delete"), ("video", f"/admin/videos/{vid}"),
                 ("upload", f"/admin/upload?tenant={tid}&folder={course}"), ("tenants", "/admin/tenants"),
                 ("tenant", f"/admin/tenants/{tenant_id}"), ("users", "/admin/users"), ("user", f"/admin/users/{pending}"),
                 ("apikeys", "/admin/apikeys"), ("webhooks", "/admin/webhooks"), ("webhook", f"/admin/webhooks/{hook}"),
                 ("audit", "/admin/audit"), ("account", "/admin/account"), ("error-404", "/admin/videos/00000000-0000-4000-8000-000000000000"),
                 ("video-tracks-legacy", f"/admin/videos/{vid}?tab=tracks")]
        if ML_VIDEO:
            pages += [("video-multilang", f"/admin/videos/{ML_VIDEO}"), ("video-tracks", f"/admin/videos/{ML_VIDEO}?tab=tracks")]

        admin_u, viewer_u = state["dilnoza.admin@demo.uz"], state["malika.viewer@demo.uz"]
        # Sign in once per role / viewport (the per-IP login limiter allows a burst of 10).
        roles = {}
        for who, email, u in (("tenant-admin", "dilnoza.admin@demo.uz", admin_u), ("viewer", "malika.viewer@demo.uz", viewer_u)):
            rp = watch(browser.new_context(**DESK).new_page())
            login(rp, email, USER_PW, u)
            check(f"{who} signed in with 2FA", "/admin/login" not in rp.url, rp.url)
            roles[who] = rp
        anon = {}
        for ctx_name, opts in (("desktop", DESK), ("mobile", MOB)):
            ap = watch(browser.new_context(**opts).new_page())
            tp = watch(browser.new_context(**opts).new_page())
            login(tp, "malika.viewer@demo.uz", USER_PW)  # stops at the 2FA step
            anon[ctx_name] = (ap, tp)
        for th in ("light", "dark"):
            set_theme(page, th)
            for name, path in pages:
                for ctx_name, pg in (("desktop", page), ("mobile", mpage)):
                    pg.goto(BASE + path)
                    audit(pg, f"{ctx_name} {th} {name}")
                    shot(pg, f"{ctx_name}-{th}-{name}")
            # video page: a freshly generated test link (desktop and phone)
            for ctx_name, pg in (("desktop", page), ("mobile", mpage)):
                pg.goto(f"{BASE}/admin/videos/{vid}")
                pg.select_option("#tl-ttl", "3600")
                pg.click("#tl-form button[value=embed]")
                pg.wait_for_function("() => ['copied', 'generated', 'error'].includes(document.getElementById('tl-form').dataset.state)", timeout=15000)
                check(f"{ctx_name} {th}: test link generated and copied", pg.get_attribute("#tl-form", "data-state") == "copied" and
                      f"/embed/{vid}?token=met." in pg.input_value("#tl-url") and pg.text_content("#tl-exp").strip() != "")
                audit(pg, f"{ctx_name} {th} video-test-link")
                shot(pg, f"{ctx_name}-{th}-video-test-link")
            if ML_VIDEO:
                # a broken subtitle file: the tab comes back with the line of the error
                page.goto(f"{BASE}/admin/videos/{ML_VIDEO}?tab=tracks")
                page.click("#subtitle-tracks .card-head summary")
                page.set_input_files("#subtitle-form input[type=file]", files=[{"name": "buzilgan.srt", "mimeType": "application/x-subrip",
                                     "buffer": "1\n00:00:01,000 --> 00:00:02,000\nYaxshi\n\n2\n00:00:03 --> 00:00:04,000\nXato\n".encode()}])
                page.select_option("#subtitle-form select[name=language]", "en")
                page.click("#subtitle-form button[type=submit]")
                page.wait_for_load_state()
                check(f"desktop {th}: subtitle error shows the line", "6-qatorda xato" in (page.text_content("#track-error") or ""),
                      page.text_content("#track-error") or "")
                audit(page, f"desktop {th} video-tracks-error")
                shot(page, f"desktop-{th}-video-tracks-error")
                # the preview player's audio menu
                page.goto(f"{BASE}/admin/videos/{ML_VIDEO}")
                page.wait_for_function("() => window.MSPlayer && MSPlayer.tracks && MSPlayer.tracks.audio().list.length > 1", timeout=20000)
                page.focus("#audio-btn")
                page.keyboard.press("ArrowDown")
                page.wait_for_timeout(300)
                shot(page, f"desktop-{th}-video-audio-menu", full=False)
                page.keyboard.press("Escape")
            # duplicate prompt (desktop): the name exists in 01-Kirish on the server; forget this
            # folder's earlier queue entries so the file is queued again
            page.evaluate("""(base) => { const k = 'admin-upload-queue:v1';
                const q = JSON.parse(localStorage.getItem(k) || '[]').filter(it => it.base !== base);
                localStorage.setItem(k, JSON.stringify(q)); }""", kirish)
            page.goto(f"{BASE}/admin/upload?tenant={tid}&folder={kirish}")
            page.set_input_files("#file-input", os.path.join(FIXTURE, "01-Kirish", "1-dars Tanishuv.mp4"))
            page.wait_for_selector("#dup-dialog[open]", timeout=30000)
            shot(page, f"desktop-{th}-upload-duplicate", full=False)
            page.click("#dup-dialog button[value=skip]")
            # mobile drawer
            mpage.goto(f"{BASE}/admin/videos")
            mpage.click(".hamburger")
            mpage.wait_for_timeout(300)
            check(f"mobile {th}: drawer opens", mpage.evaluate("() => getComputedStyle(document.getElementById('sidebar')).visibility") == "visible")
            shot(mpage, f"mobile-{th}-drawer", full=False)
            mpage.keyboard.press("Escape")
            # signed-out pages are always dark (LoginGlass), whatever the browser's colour scheme
            for ctx_name, (ap, tp) in anon.items():
                ap.emulate_media(color_scheme=th)
                for name, path in (("login", "/admin/login"), ("invite", "/admin/invite")):
                    ap.goto(BASE + path)
                    audit(ap, f"{ctx_name} {th} {name}")
                    shot(ap, f"{ctx_name}-{th}-{name}")
                tp.emulate_media(color_scheme=th)
                tp.goto(f"{BASE}/admin/login/totp")
                check(f"{ctx_name} {th}: 2FA step", "/admin/login/totp" in tp.url, tp.url)
                audit(tp, f"{ctx_name} {th} totp")
                shot(tp, f"{ctx_name}-{th}-totp")
            # role views: tenant admin and viewer (menus and buttons follow the role)
            for who, views in (("tenant-admin", [("overview", "/admin/"), ("users", "/admin/users"), ("folder", f"/admin/videos?tenant={tid}&folder={course}"),
                                                 ("video", f"/admin/videos/{vid}")]),
                               ("viewer", [("folder", f"/admin/videos?tenant={tid}&folder={course}"), ("video", f"/admin/videos/{vid}")] +
                                ([("video-tracks", f"/admin/videos/{ML_VIDEO}?tab=tracks")] if ML_VIDEO else []))):
                rp = roles[who]
                rp.goto(f"{BASE}/admin/account")
                rp.evaluate("""(th) => fetch('/admin/account/theme', {method: 'POST', credentials: 'same-origin',
                    headers: {'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content, 'X-Requested-With': 'fetch',
                              'Content-Type': 'application/x-www-form-urlencoded'}, body: 'theme=' + th})""", th)
                for name, path in views:
                    rp.goto(BASE + path)
                    audit(rp, f"{who} {th} {name}")
                    shot(rp, f"desktop-{th}-{who}-{name}")
                rp.goto(f"{BASE}/admin/videos/{vid}")
                check(f"{who} {th}: test links box {'shown' if who == 'tenant-admin' else 'hidden'}",
                      rp.url.endswith(f"/admin/videos/{vid}") and rp.locator("#player").count() == 1 and
                      (rp.locator("#test-links").count() == 1) == (who == "tenant-admin"), rp.url)
                if who == "viewer" and ML_VIDEO:
                    rp.goto(f"{BASE}/admin/videos/{ML_VIDEO}?tab=tracks")
                    check(f"viewer {th}: tracks tab read-only", rp.locator("#subtitle-tracks .track").count() > 0 and
                          rp.locator("#subtitle-form, #audio-form, form[action*='/subtitles/'], form[action*='/audio/']").count() == 0)
                if who == "viewer":
                    rp.goto(f"{BASE}/admin/videos?tenant={tid}&folder={course}")
                    check(f"viewer {th}: no upload/edit controls", rp.locator("a[href^='/admin/upload'], details.pop, a[href$='/delete']").count() == 0)
                    nav = rp.locator(".sb-nav a").all_inner_texts()
                    check(f"viewer {th}: menu has only content entries", len(nav) == 2, str(nav))
            json.dump(state, open(STATE, "w"))

        page.goto(f"{BASE}/admin/")
        with page.expect_response(lambda r: r.url.endswith("/admin/account/prefs")):
            page.click("[data-sidebar-toggle]")
        page.reload()
        check("collapsed sidebar remembered", page.evaluate("() => document.body.classList.contains('sb-collapsed')"))
        shot(page, "desktop-dark-overview-collapsed", full=False)
        with page.expect_response(lambda r: r.url.endswith("/admin/account/prefs")):
            page.click("[data-sidebar-toggle]")
        page.goto(f"{BASE}/admin/lang?l=en")
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={course}")
        shot(page, "desktop-dark-folder-en")
        page.goto(f"{BASE}/admin/lang?l=uz")
        page.goto(f"{BASE}/admin/")
        page.evaluate("""() => fetch('/admin/account/theme', {method: 'POST', credentials: 'same-origin',
            headers: {'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content, 'X-Requested-With': 'fetch',
                      'Content-Type': 'application/x-www-form-urlencoded'}, body: 'theme=system'})""")
        errs = [e for e in errors if "00000000-0000-4000-8000-000000000000" not in e and "409" not in e
                and not ("/subtitles:" in e and "status of 400" in e)]  # the deliberately broken subtitle file
        check("no console errors (CSP violations, 404s, script errors)", not errs, "; ".join(errs)[:400])
        browser.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
