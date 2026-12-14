"""Upload manager e2e (Phase 16), one browser per run, against the isolated stack:

  MBPS=4 e2e/run_admin_stack.sh e2e/upload_manager_e2e.py

The fixture is e2e/make_folder_fixture.py's nested "Kurs" folder (21 videos, 6 other files). The
proxy throttles the link (MBPS) so the uploads take long enough to move around the panel.

1. Navigation: the folder is chosen on the Upload page; while it uploads the user visits five
   panel pages through boosted links and goes back, back, forward. The page is never reloaded
   (a window marker survives), the widget is the same DOM node, bytes keep moving, the title
   shows the progress, and every upload finishes.
2. Reload: a second upload is interrupted by a reload once the server has stored at least one
   chunk of the 20 MB video. The widget says "N ta yuklash uzildi"; choosing the same folder in
   the widget continues the video from the server's offset (its first PATCH after the reload
   starts at or after the offset the server had confirmed), clips the server already holds in
   full finish without being sent again, and nothing is uploaded twice.
3. Revocation: during a third upload the same session is signed out from another tab. The
   uploads stop with the "permission withdrawn" message and a sign-in link; nothing is lost
   silently.
"""

import json
import os
import re
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ["MEDIA_BASE_URL"].rstrip("/")
PASSWORD = os.environ["ADMIN_PASSWORD"]
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs")
SHOTS = os.environ.get("E2E_SHOTS", "")
EDITOR = f"editor-{BROWSER}@example.com"
CHUNK = int(os.environ.get("CHUNK_BYTES", str(5 << 20)))  # the stack's tus chunk (UPLOAD_CHUNK_MB)

results = {"browser": BROWSER, "checks": {}, "metrics": {}}
SHOT_CSP = "Refused to apply a stylesheet because its hash"  # WebKit: logged by every Playwright screenshot
shots_taken = [0]


def check(name, ok, detail=""):
    record(results, name, ok, str(detail))
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)
    return ok


def shot(page, name):
    if SHOTS:
        page.screenshot(path=os.path.join(SHOTS, f"upw-{BROWSER}-{name}.png"), caret="initial")
        shots_taken[0] += 1


def wait_js(page, expr, timeout=30):
    end = time.time() + timeout
    while time.time() < end:
        v = page.evaluate("() => " + expr)
        if v:
            return v
        time.sleep(0.2)
    raise TimeoutError("timed out waiting for " + expr)


def widget(page):
    return json.loads(page.get_attribute("#upload-widget", "data-state") or "{}")


def wait_widget(page, pred, timeout=300, what=""):
    end = time.time() + timeout
    st = {}
    while time.time() < end:
        st = widget(page)
        if pred(st):
            return st
        time.sleep(0.5)
    stuck = page.evaluate("""() => { const k = Object.keys(localStorage).find(k => k.startsWith('admin-upload-queue:v2'));
        return JSON.parse(localStorage.getItem(k) || '[]').filter(i => !['done', 'skipped'].includes(i.status))
          .map(i => [i.name, i.status, i.progress, !!i.videoId, i.error || '']); }""")
    dup = page.evaluate("document.getElementById('dup-dialog') && document.getElementById('dup-dialog').open")
    raise TimeoutError(f"widget state {what}: {st}; unfinished {stuck}; duplicate dialog open: {dup}")


def finished(s):
    """Every queued video is done or failed (the totals add up over the whole session)."""
    return s.get("total") and s.get("active", 1) == 0 and s.get("waiting", 1) == 0 and s.get("done", 0) + s.get("failed", 0) >= s["total"]


def notice(page):
    return page.evaluate("() => { const n = document.querySelector('[data-upw-notice]'); return n && !n.hidden ? n.textContent.trim() : ''; }")


def videos_in_fixture():
    n = 0
    for _, _, names in os.walk(FIXTURE):
        n += sum(1 for x in names if os.path.splitext(x)[1].lower() in {".mp4", ".mov", ".mkv", ".webm", ".avi"})
    return n


def new_folder(page, name):
    """Creates a top-level folder through the Videos page and returns its upload page URL."""
    page.goto(BASE + "/admin/videos")
    page.click("details.pop summary")
    page.fill("details.pop input[name=name]", name)
    page.click("details.pop button[type=submit]")
    page.wait_for_selector(f'#finder .fr[data-name="{name}"]')
    fid = page.get_attribute(f'#finder .fr[data-name="{name}"]', "data-id")
    tenant = page.get_attribute("#finder", "data-tenant")
    return f"{BASE}/admin/upload?tenant={tenant}&folder={fid}"


def start_upload(page, url):
    page.goto(url)
    page.wait_for_selector("#upload-app")
    page.set_input_files("#dir-input", FIXTURE)
    wait_js(page, "!document.getElementById('upload-widget').hidden", 30)


def main():
    total = videos_in_fixture()
    errors = []
    patches = []  # (url, Upload-Offset) of every PATCH
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        page = ctx.new_page()
        shot_csp = [0]
        step = {"name": "login"}

        def on_console(m):
            if m.type != "error" or re.search(r"status of (4|5)\d\d", m.text) or "upload revoked" in m.text:
                return  # expected HTTP errors (the revocation step) are checked through the UI
            if step["name"] in ("reload", "revocation") and "/v1/uploads/" in m.text:
                return  # a chunk cut by the reload / the revocation (WebKit: "… due to access control checks")
            if BROWSER == "webkit" and m.text.startswith(SHOT_CSP):
                shot_csp[0] += 1
                return
            errors.append(step["name"] + ": " + m.text)

        page.on("console", on_console)
        def on_pageerror(e):
            if step["name"] in ("reload", "revocation") and "/v1/uploads/" in str(e):
                return  # WebKit reports the requests the reload / revocation cut as page errors
            errors.append(step["name"] + ": " + str(e))

        page.on("pageerror", on_pageerror)
        ctx.on("request", lambda r: patches.append((r.url, int(r.headers.get("upload-offset", "-1")))) if r.method == "PATCH" else None)
        page.goto(BASE + "/admin/login")
        page.fill("input[name=email]", EDITOR)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/login" not in u)

        # ---- 1. navigation --------------------------------------------------------------------
        step["name"] = "navigation"
        try:
            start_upload(page, new_folder(page, f"Nav {BROWSER}"))
            page.evaluate("window.__marker = 42; document.getElementById('upload-widget').__node = 7")
            st0 = widget(page)
            visited = []
            for href in ["/admin/videos", "/admin/", "/admin/account", "/admin/upload", "/admin/videos"]:
                page.click(f".sidebar a[href='{href}']")  # the account link is the sidebar's account block
                page.wait_for_load_state()
                time.sleep(1.2)
                visited.append((href, page.title(), page.evaluate("window.__marker"), page.evaluate("document.getElementById('upload-widget').__node")))
            page.go_back(); time.sleep(1.2)
            page.go_back(); time.sleep(1.2)
            back_url = page.url
            page.go_forward(); time.sleep(1.2)
            kept = all(v[2] == 42 and v[3] == 7 for v in visited) and page.evaluate("window.__marker") == 42 and \
                page.evaluate("document.getElementById('upload-widget').__node") == 7
            check("5 boosted pages + back/back/forward without a reload", kept, [(v[0], v[1]) for v in visited] + [back_url])
            check("title shows progress", bool(re.match(r"^\d{1,3}% · ", page.title())) or widget(page).get("done") == total, page.title())
            st1 = widget(page)
            check("uploads moved while navigating", st1.get("done", 0) > st0.get("done", 0) or st1.get("active", 0) > 0, (st0, st1))
            page.click("[data-upw=toggle]")
            shot(page, "expanded")
            st = wait_widget(page, finished, 600, "all done")
            check("every video uploaded", st.get("done") == total and not st.get("failed"), st)  # first batch: total = this folder
            hidden = wait_js(page, "document.getElementById('upload-widget').hidden", 20)
            check("widget hides after all are done", hidden)
        except Exception as e:  # noqa: BLE001 — report and continue
            check("navigation: no exception", False, repr(e)[:400])

        # ---- 2. reload resumes from the server offset ------------------------------------------
        step["name"] = "reload"
        try:
            mark = len(patches)
            start_upload(page, new_folder(page, f"Reload {BROWSER}"))
            wait_js(page, "document.querySelectorAll('[data-upw-list] li').length > 0", 30)
            # Reload once the server has stored at least one chunk of the 20 MB video: the client
            # sends a PATCH from offset >= one chunk only after the server confirmed that offset,
            # and two more chunks are still to come. The old trigger (any file with 0 < bytes sent
            # < size) also fired on the 54 KB clips: their whole body was already on its way, the
            # server stored it, and after the reload nothing was left to resume (their token
            # answers 409, finished) — in WebKit, which reports a small body's progress in steps,
            # that failed the check below now and then. e2e/upload_reload_small_e2e.py reloads in
            # that moment on purpose and checks what must happen there.
            end = time.time() + 300
            big = None
            while big is None and time.time() < end:
                big = next(((u, off) for u, off in patches[mark:] if off >= CHUNK), None)
                if big is None:
                    page.wait_for_timeout(100)  # Playwright delivers the request events meanwhile
            if big is None:
                raise TimeoutError("no PATCH from offset >= one chunk within 300 s")
            big_url = big[0]
            stored = max(off for u, off in patches[mark:] if u == big_url)  # the server has at least this
            before = len(patches)
            page.reload()
            page.wait_for_selector("#upload-widget")
            text = wait_js(page, "(() => { const n = document.querySelector('[data-upw-notice]'); return n && !n.hidden ? n.textContent : ''; })()", 20)
            m = re.search(r"(\d+) ta yuklash uzildi", text or "")
            check("reload: widget offers to resume", bool(m), (text or "").strip()[:120])
            shot(page, "interrupted")
            page.click("[data-upw=toggle]") if not page.is_visible("[data-upw=pick-folder]") else None
            with page.expect_file_chooser() as fc:
                page.click("[data-upw=pick-folder]")
            fc.value.set_files(FIXTURE)
            st = wait_widget(page, finished, 600, "resumed")
            after = patches[before:]
            first = {}
            for url, off in after:
                first.setdefault(url, off)
            check("reload: the 20 MB video continues from the server's offset", first.get(big_url, -1) >= stored > 0,
                  {"stored_before_reload": stored, "first_patch_after": first.get(big_url)})
            check("reload: everything finished, nothing failed", st.get("done") == 2 * total and not st.get("failed"), st)
            uploads_per_url = {}
            for url, off in patches:
                if off == 0:
                    uploads_per_url[url] = uploads_per_url.get(url, 0) + 1
            check("reload: no upload restarted from zero", all(n == 1 for n in uploads_per_url.values()), {u[-12:]: n for u, n in uploads_per_url.items() if n > 1})
        except Exception as e:  # noqa: BLE001
            check("reload: no exception", False, repr(e)[:400])

        # ---- 3. revocation: signed out in another tab --------------------------------------------
        step["name"] = "revocation"
        try:
            start_upload(page, new_folder(page, f"Revoke {BROWSER}"))
            wait_widget(page, lambda s: s.get("active", 0) > 0, 60, "active")
            other = ctx.new_page()
            other.goto(BASE + "/admin/account")
            other.evaluate("""() => { const f = new FormData(); f.set('_csrf', document.querySelector('meta[name=csrf-token]').content);
                return fetch('/admin/logout', { method: 'POST', body: f, credentials: 'same-origin' }).then(r => r.status); }""")
            other.close()
            text = wait_js(page, "(() => { const n = document.querySelector('[data-upw-notice]'); return n && !n.hidden ? n.textContent : ''; })()", 30)
            check("revocation: uploads stop with a clear message", "Qayta kiring" in (text or ""), (text or "").strip()[:160])
            st = widget(page)
            check("revocation: queue kept (nothing lost silently)", st.get("halted") and st.get("total", 0) > st.get("done", 0), st)
            check("revocation: sign-in link shown", page.is_visible("[data-upw-signin]") or page.evaluate("!document.querySelector('[data-upw-signin]').hidden"))
            shot(page, "revoked")
        except Exception as e:  # noqa: BLE001
            check("revocation: no exception", False, repr(e)[:400])

        check("no console errors", not errors, errors[:5])
        check("no CSP refusals beyond the screenshots' own", shot_csp[0] <= shots_taken[0], f"{shot_csp[0]} refusals, {shots_taken[0]} screenshots")
        br.close()
    results["ok"] = all(c["ok"] for c in results["checks"].values())
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
