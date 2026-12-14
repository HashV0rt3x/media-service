"""A large upload (1 GB and more) continues after a page reload, one browser per run, against the
isolated stack. Opt-in (needs a big file, so not in make e2e-admin):

  mkdir -p ~/.cache/media-e2e-big/fixture/Katta
  ln /path/to/big.mp4 ~/.cache/media-e2e-big/fixture/Katta/  # one file of 1 GB or more (.mp4)
  WORK=~/.cache/media-e2e-big CHUNK_MB=32 BROWSERS=webkit e2e/run_admin_stack.sh e2e/upload_reload_big_e2e.py

The file in $E2E_FIXTURE/Katta is chosen on the Upload page. Once the server has confirmed
RELOAD_AT (default 0.3) of it, the page is reloaded and the same file is chosen again in the
upload widget. CHUNK_MB=32 is the production default (UPLOAD_CHUNK_MB). No worker runs, so the
file only needs a video name and size: its bytes are compared, not decoded.

Checks: the widget offers to resume; after the reload the upload continues on the same tus URL,
its first PATCH from at least the offset the server had confirmed; no PATCH from 0 after the
reload and no second upload; it finishes; the stored upload ($MEDIA_DIR/uploads/<video id>) has
the source's size and SHA-256.
"""

import hashlib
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
EDITOR = f"editor-{BROWSER}@example.com"
BIG_DIR = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Katta")
MEDIA_DIR = os.environ.get("MEDIA_DIR", "/media")
RELOAD_AT = float(os.environ.get("RELOAD_AT", "0.3"))
TIMEOUT = int(os.environ.get("E2E_TIMEOUT", "1800"))

results = {"browser": BROWSER, "checks": {}, "metrics": {}}


def check(name, ok, detail=""):
    record(results, name, ok, str(detail))
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def widget(page):
    return json.loads(page.get_attribute("#upload-widget", "data-state") or "{}")


def finished(s):
    return s.get("total") and s.get("active", 1) == 0 and s.get("waiting", 1) == 0 and s.get("done", 0) + s.get("failed", 0) >= s["total"]


def poll(page, fn, timeout, what):
    end = time.time() + timeout
    while time.time() < end:
        v = fn()
        if v:
            return v
        page.wait_for_timeout(100)  # Playwright delivers the request events meanwhile
    raise TimeoutError(f"{what} within {timeout} s; widget {page.get_attribute('#upload-widget', 'data-state')}")


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for b in iter(lambda: f.read(8 << 20), b""):
            h.update(b)
    return h.hexdigest()


def main():
    names = sorted(os.listdir(BIG_DIR))
    if len(names) != 1:
        sys.exit(f"{BIG_DIR}: want exactly one file, got {names}")
    src = os.path.join(BIG_DIR, names[0])
    size = os.path.getsize(src)
    check("the file is at least 1 GB", size >= 10**9, f"{names[0]}: {size} bytes")
    sent, acked, errors = [], [], []  # sent: (t, url, Upload-Offset, method); acked: (url, Upload-Offset of a 204)
    step = {"name": "login"}
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        page = ctx.new_page()

        def on_console(m):
            if m.type != "error" or re.search(r"status of (4|5)\d\d", m.text):
                return
            if step["name"] == "reload" and "/v1/uploads/" in m.text:
                return  # the chunk the reload cut (WebKit: "… due to access control checks")
            errors.append(step["name"] + ": " + m.text)

        def on_pageerror(e):
            if step["name"] == "reload" and "/v1/uploads/" in str(e):
                return
            errors.append(step["name"] + ": " + str(e))

        page.on("console", on_console)
        page.on("pageerror", on_pageerror)
        ctx.on("request", lambda r: sent.append((time.time(), r.url.split("?")[0], int(r.headers.get("upload-offset", "-1")), r.method))
               if "/v1/uploads/" in r.url and r.method in ("PATCH", "HEAD") else None)
        ctx.on("response", lambda r: acked.append((r.url.split("?")[0], int(r.headers.get("upload-offset", "-1"))))
               if "/v1/uploads/" in r.url and r.request.method == "PATCH" and r.status == 204 else None)

        page.goto(BASE + "/admin/login")
        page.fill("input[name=email]", EDITOR)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/login" not in u)

        step["name"] = "upload"
        name = f"Katta {BROWSER} {int(time.time())}"
        page.goto(BASE + "/admin/videos")
        page.click("details.pop summary")
        page.fill("details.pop input[name=name]", name)
        page.click("details.pop button[type=submit]")
        page.wait_for_selector(f'#finder .fr[data-name="{name}"]')
        fid = page.get_attribute(f'#finder .fr[data-name="{name}"]', "data-id")
        tenant = page.get_attribute("#finder", "data-tenant")
        page.goto(f"{BASE}/admin/upload?tenant={tenant}&folder={fid}")
        page.wait_for_selector("#upload-app")
        t0 = time.time()
        page.set_input_files("#file-input", src)
        poll(page, lambda: any(off >= RELOAD_AT * size for _, off in acked), TIMEOUT, f"{RELOAD_AT:.0%} confirmed")
        url = acked[-1][0]
        stored = max(off for u, off in acked if u == url)
        t_reload = time.time()

        step["name"] = "reload"
        before = len(sent)
        page.reload()
        page.wait_for_selector("#upload-widget")
        text = poll(page, lambda: page.evaluate("() => { const n = document.querySelector('[data-upw-notice]'); return n && !n.hidden ? n.textContent.trim() : ''; }"),
                    20, "the resume notice")
        check("reload: widget offers to resume", bool(re.search(r"1 ta yuklash uzildi", text)), text[:120])
        if not page.is_visible("[data-upw=pick-files]"):
            page.click("[data-upw=toggle]")
        with page.expect_file_chooser() as fc:
            page.click("[data-upw=pick-files]")
        fc.value.set_files(src)
        st = poll(page, lambda: (lambda s: s if finished(s) else None)(widget(page)), TIMEOUT, "finished")
        t1 = time.time()
        after = sent[before:]
        patches_after = [(u, off) for _, u, off, m in after if m == "PATCH"]
        first = next((off for u, off in patches_after if u == url), None)
        check("reload: the upload continues from the server's offset", first is not None and first >= stored > 0,
              {"confirmed_before_reload": stored, "first_patch_after": first, "heads_after": sum(1 for *_, m in after if m == "HEAD")})
        check("reload: no PATCH from 0 and no second upload after the reload",
              all(off > 0 for _, off in patches_after) and {u for u, _ in patches_after} <= {url},
              sorted({(u[-12:], off) for u, off in patches_after if off == 0 or u != url}))
        check("the upload finished, nothing failed", st.get("done") == 1 and not st.get("failed"), st)

        stored_file = os.path.join(MEDIA_DIR, "uploads", url.rsplit("/", 1)[-1])
        same = os.path.exists(stored_file) and os.path.getsize(stored_file) == size and sha256(stored_file) == sha256(src)
        check("the stored upload is byte-identical to the source (size, SHA-256)", same, stored_file)
        check("no console errors", not errors, "; ".join(errors)[:400])
        results["metrics"] = {"size": size, "chunk_patches": sum(1 for *_, m in sent if m == "PATCH"),
                              "seconds_to_reload": round(t_reload - t0, 1), "seconds_after_reload": round(t1 - t_reload, 1),
                              "confirmed_before_reload": stored, "first_patch_after": first}
        br.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


main()
