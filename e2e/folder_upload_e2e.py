"""Folder upload e2e (Phase 12 Part 3), one browser per run, against the isolated stack:

  python3 -I e2e/make_folder_fixture.py ~/.cache/media-e2e-admin/fixture   # once
  WORKER=1 e2e/run_admin_stack.sh e2e/folder_upload_e2e.py   # without WORKER=1: no transcoding

The fixture is made by e2e/make_folder_fixture.py (nested "Kurs" folder: 21 videos, 6 other files).
Steps: create a destination folder in the UI → choose the whole "Kurs" directory with the folder
picker → the 2nd chunk of the 20 MB video is refused and the page is reloaded mid-upload → the
queue shows it waiting → the same folder is chosen again → it resumes at a non-zero offset (tus)
and nothing else is uploaded twice → the folder tree, titles (= file names without extension) and
skipped non-video files are checked through the admin UI → a duplicate name asks skip / replace /
keep both.
"""

import json
import os
import re
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record
from v3_preview_shots import serve_media

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ["MEDIA_BASE_URL"].rstrip("/")
EMAIL, PASSWORD = os.environ["ADMIN_EMAIL"], os.environ["ADMIN_PASSWORD"]
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Kurs")
SHOTS = os.environ.get("E2E_SHOTS", "")
CHUNK = 8 * 1024 * 1024
VIDEO_EXT = {".mp4", ".mov", ".mkv", ".webm", ".avi"}

results = {"browser": BROWSER, "checks": {}}
TENANT = os.environ.get("E2E_TENANT", "Demo")
WORKER = os.environ.get("E2E_WORKER", "1") == "1"


def top_videos(page):
    """Titles of the videos directly in the folder shown (the Finder list, Phase 16)."""
    page.wait_for_selector("#finder")
    return page.eval_on_selector_all('#finder .fr-video[aria-level="1"]', "els => els.map(e => e.dataset.name)")


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def expected_tree():
    """relative folder path ("" = Kurs itself) -> sorted titles, and the non-video files."""
    tree, others = {}, []
    for dirpath, _, names in os.walk(FIXTURE):
        rel = os.path.relpath(dirpath, FIXTURE)
        rel = "" if rel == "." else rel
        tree.setdefault(rel, [])
        for n in names:
            stem, ext = os.path.splitext(n)
            if ext.lower() in VIDEO_EXT:
                tree[rel].append(stem)
            else:
                others.append(n)
    return {k: sorted(v) for k, v in tree.items()}, sorted(others)


def state(page):
    return json.loads(page.get_attribute("#upload-app", "data-state") or "{}")


def wait_state(page, pred, timeout=300, what=""):
    end = time.time() + timeout
    st = {}
    while time.time() < end:
        st = state(page)
        if pred(st):
            return st
        page.wait_for_timeout(500)
    raise SystemExit(f"timeout waiting for {what}: {st}")


SHOOTING = {"on": False, "artifacts": 0}


def shot(page, name):
    if SHOTS:
        # Playwright's WebKit screenshots inject a <style>; the strict CSP refuses it and WebKit
        # logs that as a console error. Such messages during a screenshot are counted apart.
        SHOOTING["on"] = True
        page.screenshot(path=os.path.join(SHOTS, f"{name}.png"), full_page=True)
        page.wait_for_timeout(300)
        SHOOTING["on"] = False


def main():
    exp, others = expected_tree()
    n_videos = sum(len(v) for v in exp.values())
    errors = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        browser = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = browser.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        if WORKER:  # transcoded videos have posters and players; the stack has no nginx to serve them
            ctx.route(re.compile(r"^https://[^/]+/hls/"), serve_media)
        page = ctx.new_page()
        def on_console(m):
            if m.type != "error":
                return
            if SHOOTING["on"] and m.text.startswith("Refused to apply a stylesheet"):
                SHOOTING["artifacts"] += 1  # the screenshot tool's own style, not the app's
                return
            errors.append(f"{m.text} @ {page.url} {m.location}")

        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.on("dialog", lambda d: d.accept())  # beforeunload while uploads run

        page.goto(f"{BASE}/admin/login")
        page.fill("input[name=email]", EMAIL)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(f"{BASE}/admin/**")
        page.goto(f"{BASE}/admin/videos")
        tid = page.locator("select[name=tenant] option", has_text=TENANT).first.get_attribute("value")

        # destination folder, created through the UI
        dest = f"e2e-{BROWSER}-{int(time.time())}"
        page.goto(f"{BASE}/admin/videos?tenant={tid}")
        page.locator("details.pop").first.locator("summary").click()
        page.fill("form[action='/admin/folders'] input[name=name]", dest)
        page.click("form[action='/admin/folders'] button[type=submit]")
        page.wait_for_selector(f'#finder .fr-folder[data-name="{dest}"]')
        dest_id = page.get_attribute(f'#finder .fr-folder[data-name="{dest}"]', "data-id")
        check("destination folder created in the UI", bool(dest_id))

        # "Upload here" from the folder view opens the upload page with this folder as destination
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={dest_id}")
        page.click(f".page-actions a[href*='/admin/upload'][href*='folder={dest_id}']")
        page.wait_for_url("**/admin/upload?**")
        check("upload here: destination preselected", page.eval_on_selector("#target-folder", "s => s.value") == dest_id
              and page.text_content("#dest-text").endswith(dest), page.text_content("#dest-text"))

        # 1st pass: folder picker; the big file's 2nd chunk is refused until the reload
        refused = {"n": 0, "on": True}

        def flaky(route):
            r = route.request
            if refused["on"] and r.method == "PATCH" and int(r.headers.get("upload-offset", "0")) >= CHUNK:
                refused["n"] += 1
                route.abort()
                return
            route.continue_()

        page.route("**/v1/uploads/**", flaky)
        page.set_input_files("#dir-input", FIXTURE)
        st = wait_state(page, lambda s: s.get("done", 0) >= n_videos - 1 and s.get("total") == n_videos, what="small files")
        check("non-video files skipped", st.get("skipped") == len(others), f"skipped={st.get('skipped')} want={len(others)}")
        end = time.time() + 60
        while refused["n"] == 0 and time.time() < end:
            page.wait_for_timeout(250)
        check("big upload interrupted after its first chunk", refused["n"] > 0, f"refused={refused['n']}")
        check("before reload: no resume note", not page.is_visible("#waiting-note"))
        big = page.locator("#queue-list li", has_text="katta-video")
        shot(page, f"upload-queue-{BROWSER}")
        page.reload()
        refused["on"] = False
        page.unroute("**/v1/uploads/**")
        big = page.locator("#queue-list li", has_text="katta-video")
        check("after reload: interrupted file waits for the file", big.get_attribute("data-status") == "waiting",
              big.get_attribute("data-status"))
        check("after reload: resume note shown", page.is_visible("#waiting-note"))
        shot(page, f"upload-waiting-{BROWSER}")

        # 2nd pass: the same folder again → only the big file continues, from its offset
        offsets, creates = [], []
        page.on("request", lambda r: r.method == "PATCH" and "/v1/uploads/" in r.url and offsets.append(int(r.headers.get("upload-offset", "-1"))))
        page.on("request", lambda r: r.method == "POST" and r.url.endswith("/admin/upload/create") and creates.append(r.url))
        page.set_input_files("#dir-input", FIXTURE)
        st = wait_state(page, lambda s: s.get("done") == n_videos, what="all uploads")
        check("all videos uploaded", st.get("done") == n_videos and st.get("failed") == 0, json.dumps(st))
        check("resumed from the server offset, not from 0", offsets and min(offsets) >= CHUNK, f"offsets={offsets[:5]}")
        check("nothing uploaded twice (no new videos created)", not creates, f"creates={len(creates)}")

        # structure, titles, skipped files — read back through the admin UI
        got, folder_ids = {}, {}

        def walk(fid, rel):
            page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={fid}")
            got[rel] = sorted(top_videos(page))
            folder_ids[rel] = fid
            subs = page.eval_on_selector_all('#finder .fr-folder[aria-level="1"]', "els => els.map(e => [e.dataset.name, e.dataset.id])")
            for name, sid in subs:
                walk(sid, f"{rel}/{name}" if rel else name)

        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={dest_id}")
        kurs = page.get_attribute('#finder .fr-folder[data-name="Kurs"]', "data-id")
        walk(kurs, "")
        check("folder structure and titles preserved", got == exp,
              "" if got == exp else json.dumps({"got": got, "want": exp}, ensure_ascii=False)[:600])
        flat = " ".join(sum(got.values(), []))
        check("non-video files not uploaded", not any(os.path.splitext(o)[0] in flat for o in others if o != "README.md"))

        # duplicate name → dialog → keep both
        page.goto(f"{BASE}/admin/upload?tenant={tid}&folder={folder_ids['01-Kirish']}")
        page.set_input_files("#file-input", os.path.join(FIXTURE, "01-Kirish", "1-dars Tanishuv.mp4"))
        page.wait_for_selector("#dup-dialog[open]", timeout=30000)
        shot(page, f"upload-duplicate-{BROWSER}")
        page.click("#dup-dialog button[value=keep]")
        wait_state(page, lambda s: s.get("done", 0) >= n_videos + 1, what="duplicate upload")
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={folder_ids['01-Kirish']}")
        titles = top_videos(page)
        check("duplicate: keep both → “(2)”", "1-dars Tanishuv (2)" in titles and "1-dars Tanishuv" in titles, str(titles))
        # and skip leaves the folder unchanged
        page.goto(f"{BASE}/admin/upload?tenant={tid}&folder={folder_ids['01-Kirish']}")
        page.set_input_files("#file-input", os.path.join(FIXTURE, "01-Kirish", "2-dars Xavfsizlik.mp4"))
        page.wait_for_selector("#dup-dialog[open]", timeout=30000)
        page.click("#dup-dialog button[value=skip]")
        page.wait_for_timeout(1000)
        page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={folder_ids['01-Kirish']}")
        titles = top_videos(page)
        check("duplicate: skip → nothing added", titles.count("2-dars Xavfsizlik") == 1 and len(titles) == 4, str(titles))

        # the uploaded files are real videos: the first lesson folder finishes transcoding
        # (only where a worker runs: e2e/run_admin_stack.sh sets E2E_WORKER=0 unless WORKER=1)
        end = time.time() + (300 if WORKER else 0)
        states = []
        while time.time() < end:
            page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={folder_ids['01-Kirish']}")
            states = [s.lower() for s in page.locator('#finder .fr-video[aria-level="1"] .fc-status .badge[class*=badge-]').all_inner_texts()]
            if states and all(s in ("tayyor", "ready") for s in states):
                break
            page.wait_for_timeout(3000)
        if WORKER:
            check("uploaded videos transcode to ready", states and all(s in ("tayyor", "ready") for s in states), str(states))
        if SHOTS:
            page.goto(f"{BASE}/admin/videos?tenant={tid}&folder={kurs}")
            shot(page, f"folder-view-{BROWSER}")

        # aborted chunks show up as failed requests; everything else counts (CSP, 404, script errors)
        errs = [e for e in errors if "/v1/uploads/" not in e and "ERR_FAILED" not in e and "Load failed" not in e
                and "NS_ERROR" not in e and "aborted" not in e.lower()
                and "409" not in e]  # duplicate names answer 409 Conflict by design
        check("no console errors", not errs, "; ".join(errs)[:600] +
              (f" (ignored {SHOOTING['artifacts']} CSP refusals of the screenshot tool's style)" if SHOOTING["artifacts"] else ""))
        browser.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
