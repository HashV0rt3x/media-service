"""A reload while the only uploads on their way are small files already sent whole: the WebKit
failure of upload_manager_e2e.py's old reload step, made deterministic. One browser per run,
against the isolated stack:

  MBPS=4 e2e/run_admin_stack.sh e2e/upload_reload_small_e2e.py

Four clips of about 54 KB from e2e/make_folder_fixture.py's "Kurs" (one PATCH carries a whole
clip) are chosen on the Upload page. Three upload at once (MAX_PARALLEL), the fourth waits for a
slot. A hook in the page keeps the uploader from hearing the answer to each PATCH once its body
has gone out, so the reload lands where it landed by chance in WebKit: the server has stored the
three clips in full, the browser has not been told, and the fourth has not started. The same
four files are then chosen again in the widget.

The old step failed in that moment with "resumed: 0, first offsets 0, 0, 0, 0, 0": it wanted an
upload interrupted by the reload to continue from an offset above 0, and the zero offsets were
the first chunks of clips that had not started. Here the same numbers come out (resumed 0, first
offsets [0]), and what must happen is checked: the three clips are not sent again (their upload
token answers 409: finished), the fourth is uploaded once from 0, no upload restarts from zero,
all four end as done and nothing fails.
"""

import json
import os
import re
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record
from upload_manager_e2e import BASE, BROWSER, EDITOR, PASSWORD, SHOT_CSP, finished, new_folder, wait_js, wait_widget

KURS = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs")
FILES = [os.path.join(KURS, f) for f in ("01-Kirish/1-dars Tanishuv.mp4", "01-Kirish/2-dars Xavfsizlik.mp4",
                                         "01-Kirish/3-dars Asboblar.mov", "04-Yakun/Loyiha.mp4")]
MEDIA_DIR = os.environ.get("MEDIA_DIR", "/media")
# Once a PATCH's body is out (xhr.upload "load", which comes before any part of the answer), the
# answer is no longer delivered to tus-js-client, which waits for it (it sets no timeout). Only
# while the page has window.__holdAnswers set: the reload clears it.
HOLD = """(() => {
  const open = XMLHttpRequest.prototype.open, send = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function (method, url) {
    this.__method = method; this.__url = String(url);
    return open.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function () {
    if (window.__holdAnswers && this.__method === "PATCH" && this.__url.includes("/v1/uploads/")) {
      const xhr = this;
      xhr.upload.addEventListener("load", () => {
        xhr.onload = xhr.onerror = xhr.onabort = xhr.ontimeout = xhr.onreadystatechange = null;
        (window.__held = window.__held || []).push(xhr.__url);
      });
    }
    return send.apply(this, arguments);
  };
})();"""

results = {"browser": BROWSER, "checks": {}}


def check(name, ok, detail=""):
    record(results, name, ok, str(detail))
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def vid(url):
    return url.split("?")[0].rstrip("/").rsplit("/", 1)[-1]


def stored_size(video_id):
    f = os.path.join(MEDIA_DIR, "uploads", video_id)
    return os.path.getsize(f) if os.path.exists(f) else -1


def main():
    log, errors = [], []  # log: (phase, kind, url, Upload-Offset / status / body)
    phase = {"v": "before"}
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        ctx.add_init_script(HOLD)
        page = ctx.new_page()

        def on_console(m):
            if m.type != "error" or re.search(r"status of (4|5)\d\d", m.text):
                return  # the 409 answers to the upload tokens are expected
            if phase["v"] == "reload" and "/v1/uploads/" in m.text:
                return  # the held PATCHes, cut by the reload (WebKit: "… due to access control checks")
            if BROWSER == "webkit" and m.text.startswith(SHOT_CSP):
                return
            errors.append(f"{phase['v']}: {m.text}")

        def on_request(r):
            if "/v1/uploads" in r.url and r.method in ("POST", "PATCH", "HEAD"):
                log.append((phase["v"], r.method, r.url, int(r.headers.get("upload-offset", "-1"))))
            elif r.url.endswith("/admin/upload/create"):
                log.append((phase["v"], "CREATE", r.url, r.post_data or ""))

        page.on("console", on_console)
        page.on("pageerror", lambda e: None if phase["v"] == "reload" and "/v1/uploads/" in str(e) else errors.append(f"{phase['v']}: {e}"))
        ctx.on("request", on_request)
        ctx.on("response", lambda r: log.append((phase["v"], "TOKEN", r.url, r.status)) if r.url.endswith("/admin/upload/token") else None)

        page.goto(BASE + "/admin/login")
        page.fill("input[name=email]", EDITOR)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/login" not in u)

        page.goto(new_folder(page, f"Small {BROWSER} {int(time.time())}"))
        page.wait_for_selector("#upload-app")
        page.evaluate("window.__holdAnswers = true")
        page.set_input_files("#file-input", FILES)
        held = wait_js(page, "(window.__held || []).length === 3 && window.__held", 60)
        ids = [vid(u) for u in held]
        sizes = sorted(os.path.getsize(f) for f in FILES[:3])
        stored = []
        end = time.time() + 20  # the bodies drain through the throttled proxy
        while time.time() < end:
            stored = sorted(stored_size(i) for i in ids)
            if stored == sizes:
                break
            page.wait_for_timeout(200)
        page.wait_for_timeout(1000)  # nothing else starts: the three hold every slot
        queue = page.evaluate("""() => { const k = Object.keys(localStorage).find(k => k.startsWith('admin-upload-queue:v2'));
            return JSON.parse(localStorage.getItem(k) || '[]').map(i => [i.name, i.status]); }""")
        statuses = sorted(st for _, st in queue)
        check("before the reload: the server holds three clips in full, the page has them uploading and the fourth waiting",
              stored == sizes and statuses == ["queued", "uploading", "uploading", "uploading"] and len({u for _, m, u, _ in log if m == "PATCH"}) == 3,
              {"stored": stored, "sizes": sizes, "queue": queue})

        phase["v"] = "reload"
        page.reload()
        page.wait_for_selector("#upload-widget")
        text = wait_js(page, "(() => { const n = document.querySelector('[data-upw-notice]'); return n && !n.hidden ? n.textContent : ''; })()", 20)
        m = re.search(r"(\d+) ta yuklash uzildi", text or "")
        check("reload: the widget offers to continue", bool(m) and int(m.group(1)) >= 3, (text or "").strip()[:120])
        phase["v"] = "after"
        if not page.is_visible("[data-upw=pick-files]"):
            page.click("[data-upw=toggle]")
        with page.expect_file_chooser() as fc:
            page.click("[data-upw=pick-files]")
        fc.value.set_files(FILES)
        st = wait_widget(page, finished, 120, "finished after the reload")
        page.wait_for_timeout(500)

        after = [(k, u, v) for ph, k, u, v in log if ph == "after"]
        first = {}
        for k, u, v in after:
            if k == "PATCH":
                first.setdefault(vid(u), v)
        resumed = [i for i, off in first.items() if off > 0]
        check("reproduced: the old step's numbers (resumed 0, first offsets [0]), from a correct upload",
              not resumed and sorted(first.values()) == [0], {"resumed": len(resumed), "first_offsets": sorted(first.values())})
        again = sorted((vid(u)[:8], v) for k, u, v in after if k == "PATCH" and vid(u) in ids)
        check("the three clips are not sent again", not again, again)
        tokens = [v for k, u, v in after if k == "TOKEN"]
        check("their upload tokens answer 409 (finished)", tokens == [409, 409, 409], tokens)
        creates = [v for k, u, v in after if k == "CREATE"]
        check("only the fourth clip is created after the reload", len(creates) == 1 and "Loyiha.mp4" in creates[0], creates)
        zero = {}
        for _, k, u, v in log:
            if k == "PATCH" and v == 0:
                zero[vid(u)] = zero.get(vid(u), 0) + 1
        check("no upload restarted from zero", len(zero) == 4 and all(n == 1 for n in zero.values()), zero)
        check("all four end as done, nothing failed", st.get("done") == 4 and not st.get("failed"), st)
        check("no console errors", not errors, "; ".join(errors)[:400])
        br.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
