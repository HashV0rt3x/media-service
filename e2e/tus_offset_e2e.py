"""Large uploads survive a connection cut in the middle of a chunk, without 409 (ADR 0015).

Run against an api behind e2e/tus_cut_proxy.py (see e2e/run_tus_offset.sh, which sets up an
isolated api + throwaway Postgres + fixtures and runs this for each browser):

  ADMIN_EMAIL=… ADMIN_PASSWORD=… E2E_BROWSER=chrome|firefox|webkit MEDIA_BASE_URL=https://localhost:9443 \
  E2E_FILES=/fixture/big-2g.mp4,/fixture/big-5g.mp4 CUT_LOG=/work/cuts.jsonl MEDIA_DIR=/media \
  python3 e2e/tus_offset_e2e.py

Checks: every file finishes; no tus response is 409; after every cut the upload continued
from what the server had stored: either tus-js-client asked HEAD and PATCHed from that
offset, or the browser re-sent the cut request on its own and the server dropped the part it
already had (tusstore.ResumeStalePatch); the stored upload is byte-identical to the source.
"""

import hashlib
import json
import os
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ.get("MEDIA_BASE_URL", "https://localhost:9443").rstrip("/")
EMAIL, PASSWORD = os.environ["ADMIN_EMAIL"], os.environ["ADMIN_PASSWORD"]
FILES = [f for f in os.environ["E2E_FILES"].split(",") if f]
CUT_LOG = os.environ["CUT_LOG"]
MEDIA_DIR = os.environ.get("MEDIA_DIR", "/media")
TIMEOUT = int(os.environ.get("E2E_TIMEOUT", "3600"))
TENANT = os.environ.get("E2E_TENANT", "Demo")

results = {"browser": BROWSER, "checks": {}}


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def step(msg):
    print(f"# .... [{BROWSER}] {msg}", file=sys.stderr, flush=True)


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while True:
            b = f.read(8 << 20)
            if not b:
                return h.hexdigest()
            h.update(b)


def events():
    with open(CUT_LOG) as f:
        return [json.loads(line) for line in f if line.strip()]


def main():
    statuses, errors = {}, []
    start_log = len(events()) if os.path.exists(CUT_LOG) else 0
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        browser = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = browser.new_context(ignore_https_errors=True, locale="uz-UZ")
        page = ctx.new_page()

        def on_response(r):
            if "/v1/uploads" in r.url:
                key = f"{r.request.method} {r.status}"
                statuses[key] = statuses.get(key, 0) + 1
        page.on("response", on_response)

        def on_console(m):
            # the proxy resets connections on purpose: the browser reports those
            if m.type == "error" and not any(s in m.text for s in ("ERR_CONNECTION", "NetworkError", "network", "Failed to load resource", "tus:")):
                errors.append(m.text)
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(str(e)))

        step("login")
        page.goto(f"{BASE}/admin/login")
        page.fill("input[name=email]", EMAIL)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(lambda u: "/admin/" in u and "/admin/login" not in u)  # login itself matches /admin/**
        page.goto(f"{BASE}/admin/videos")
        tid = page.locator("select[name=tenant] option", has_text=TENANT).first.get_attribute("value")
        page.goto(f"{BASE}/admin/upload?tenant={tid}")
        meta = page.locator("meta[name=upload-chunk-bytes]")
        chunk = int(meta.get_attribute("content") or 0) if meta.count() else 0
        want = int(os.environ.get("EXPECT_CHUNK", str(32 << 20)))
        if want:  # EXPECT_CHUNK=0: a build from before the setting (API_REF=…)
            check("chunk size comes from the server", chunk == want, str(chunk))

        step("choose files")
        t0 = time.time()
        page.set_input_files("#file-input", FILES)
        step("uploading")
        st = {}
        while time.time() - t0 < TIMEOUT:
            st = json.loads(page.get_attribute("#upload-app", "data-state") or "{}")
            if st.get("total") and st.get("done", 0) + st.get("failed", 0) == st["total"] and st.get("active", 0) == 0:
                break
            page.wait_for_timeout(1000)
            if int(time.time() - t0) % 30 == 0:
                step(f"{json.dumps(st)}")
        took = time.time() - t0
        rows = page.evaluate("""() => Array.from(document.querySelectorAll('#queue-list li')).map(li => ({
            path: li.dataset.path, video: li.dataset.videoId, status: li.dataset.status,
            reason: (li.querySelector('.reason') || {}).textContent || ''}))""")
        check("all files uploaded", st.get("done") == len(FILES) and not st.get("failed"),
              f"{json.dumps(st)} in {took:.0f}s; {json.dumps(rows)[:400]}")
        check("no tus response was 409", not any(k.endswith(" 409") for k in statuses), json.dumps(statuses))
        browser.close()

    # ---- what the proxy saw ----------------------------------------------------------------
    evs = events()[start_log:]
    by_upload = {}
    for e in evs:
        if e.get("upload"):
            by_upload.setdefault(e["upload"], []).append(e)
    cuts_ok, cut_details = True, []
    ncuts = 0
    for uid, es in by_upload.items():
        for i, e in enumerate(es):
            if e["event"] != "cut":
                continue
            ncuts += 1
            after = es[i + 1:]
            nxt = next((x for x in after if x["event"] == "patch"), None)
            heads = [x for x in after if x["event"] == "head" and (nxt is None or x["t"] <= nxt["t"])]
            lo, hi = e["offset"] + e["forwarded"], e["offset"] + e["forwarded"] + e["kept"]
            if nxt is not None and not heads and nxt["offset"] == e["offset"]:
                # the browser re-sent the cut request itself (reused keep-alive connection); the
                # server dropped what it already had and continued (tusstore.ResumeStalePatch),
                # so the client's next chunk follows the re-sent one
                later = next((x for x in after if x["event"] == "patch" and x["offset"] != e["offset"]), None)
                ok = later is None or later["offset"] == e["offset"] + e["length"]
                how = f"browser re-sent the chunk -> next PATCH@{later and later['offset']}"
            else:
                ok = nxt is not None and bool(heads) and lo <= nxt["offset"] <= hi
                how = f"HEAD x{len(heads)} -> PATCH@{nxt and nxt['offset']}"
            cuts_ok &= ok
            cut_details.append(f"{uid[:8]} cut@{e['offset']}+{e['forwarded']}(+{e['kept']} late): {how}")
    check("every upload was cut mid-chunk", ncuts >= len(FILES), f"{ncuts} cuts")
    check("after each cut the upload continues from the server's offset (nothing stored twice or skipped)", cuts_ok, "; ".join(cut_details))

    # ---- what the server stored ----------------------------------------------------------------
    for f in FILES:
        name = os.path.basename(f)
        row = next((r for r in rows if r["path"] and r["path"].endswith(name)), None)
        stored = os.path.join(MEDIA_DIR, "uploads", row["video"]) if row and row.get("video") else ""
        same = bool(stored) and os.path.exists(stored) and os.path.getsize(stored) == os.path.getsize(f) and sha256(stored) == sha256(f)
        check(f"{name}: stored file is byte-identical", same, stored)

    check("no console errors", not errors, "; ".join(errors)[:400])
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
