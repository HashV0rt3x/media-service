"""Folder upload with subtitle/audio sidecars (Phase 13), one browser per run, against the
isolated stack:

  python3 -I e2e/make_sidecar_fixture.py ~/.cache/media-e2e-admin/fixture   # once
  WORKER=1 e2e/run_admin_stack.sh e2e/sidecar_upload_e2e.py   # without WORKER=1: no transcoding

The fixture is made by e2e/make_sidecar_fixture.py ("Tillar": 1-dars.mp4 with .uz.srt (UTF-8),
.ru.srt (Windows-1251) and .ru.m4a; 2-dars.mp4 with .uz.vtt and a code-less 2-dars.srt (attached
in the language chosen on the page, English here); plus 3-dars.uz.srt without a video, izoh.srt
without a video, 1-dars.xx.srt with an unknown language and readme.txt).
Steps: new destination folder → "Upload here" → choose the folder → the matches are shown in
the queue with their videos → everything uploads → skipped files carry their reason → the
tracks tab of each video lists the attached subtitles and audio language.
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
FIXTURE = os.path.join(os.environ.get("E2E_FIXTURE", "/fixture"), "Tillar")
SHOTS = os.environ.get("E2E_SHOTS", "")
TENANT = os.environ.get("E2E_TENANT", "Demo")
WORKER = os.environ.get("E2E_WORKER", "1") == "1"  # e2e/run_admin_stack.sh: a worker only with WORKER=1

results = {"browser": BROWSER, "checks": {}}


def goto(page, url):
    """Opens url and loads every font face its text needs before going on. The extra subsets
    (latin-ext, cyrillic-ext) load when a page first holds their characters (the tracks tab's
    language lists: Azərbaycanca, Қазақша), and Firefox starts that download only after the load
    event; leaving the page before it ends cuts it, and Firefox logs a console error
    (NS_BINDING_ABORTED) that a user never notices. document.fonts.load() asks for the faces at
    once and resolves when they are in."""
    page.goto(url)
    page.evaluate("""() => Promise.all(['400 16px Inter', "600 16px 'Space Grotesk'"].map(f =>
        document.fonts.load(f, document.documentElement.textContent))).then(() => document.fonts.ready).then(() => true)""")


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def state(page):
    return json.loads(page.get_attribute("#upload-app", "data-state") or "{}")


def rows(page):
    return page.evaluate("""() => Array.from(document.querySelectorAll('#queue-list li')).map(li => ({
        name: li.querySelector('strong').textContent, kind: li.dataset.kind, lang: li.dataset.lang || '',
        status: li.dataset.status, where: li.querySelector('.up-path').textContent,
        reason: (li.querySelector('.reason') || {}).textContent || ''}))""")


def main():
    errors = []
    shooting = {"on": False, "artifacts": 0}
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
            if shooting["on"] and m.text.startswith("Refused to apply a stylesheet"):
                shooting["artifacts"] += 1
                return
            errors.append(f"{m.text} @ {page.url}")
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(str(e)))
        page.on("dialog", lambda d: d.accept())

        def shot(name):
            if not SHOTS:
                return
            shooting["on"] = True
            page.screenshot(path=os.path.join(SHOTS, name + ".png"), full_page=True)
            page.wait_for_timeout(300)
            shooting["on"] = False

        page.goto(f"{BASE}/admin/login")
        page.fill("input[name=email]", EMAIL)
        page.fill("input[name=password]", PASSWORD)
        page.click("button[type=submit]")
        page.wait_for_url(f"{BASE}/admin/**")
        goto(page, f"{BASE}/admin/videos")
        tid = page.locator("select[name=tenant] option", has_text=TENANT).first.get_attribute("value")

        dest = f"tillar-{BROWSER}-{int(time.time())}"
        goto(page, f"{BASE}/admin/videos?tenant={tid}")
        page.locator("details.pop").first.locator("summary").click()
        page.fill("form[action='/admin/folders'] input[name=name]", dest)
        page.click("form[action='/admin/folders'] button[type=submit]")
        page.wait_for_selector(f'#finder .fr-folder[data-name="{dest}"]')
        dest_id = page.get_attribute(f'#finder .fr-folder[data-name="{dest}"]', "data-id")
        goto(page, f"{BASE}/admin/videos?tenant={tid}&folder={dest_id}")
        page.click(f".page-actions a[href*='/admin/upload'][href*='folder={dest_id}']")
        page.wait_for_url("**/admin/upload?**")

        # the queue is rendered synchronously when files are added: matches are visible before
        # any sidecar is sent (they wait for their video to be created on the server)
        page.select_option("#sub-lang", "en")  # for 2-dars.srt (no language code in the name)
        page.set_input_files("#dir-input", FIXTURE)
        page.wait_for_selector("#queue-list li[data-kind=subtitle]")
        early = rows(page)
        by = {r["name"]: r for r in early}
        matched = [n for n in ("1-dars.uz.srt", "1-dars.ru.srt", "1-dars.ru.m4a", "2-dars.uz.vtt", "2-dars.srt") if n in by]
        check("all five sidecars matched and shown before they upload",
              len(matched) == 5 and all(by[n]["status"] in ("matched", "uploading", "done") for n in matched), json.dumps(early, ensure_ascii=False)[:600])
        check("sidecar rows name their video and language",
              "1-dars.mp4" in by["1-dars.uz.srt"]["where"] and "Oʻzbekcha" in by["1-dars.uz.srt"]["where"] and
              "Русский" in by["1-dars.ru.m4a"]["where"] and by["1-dars.ru.m4a"]["kind"] == "audio" and
              "2-dars.mp4" in by["2-dars.srt"]["where"] and "English" in by["2-dars.srt"]["where"], by["2-dars.srt"]["where"])
        check("the video row lists its attached languages",
              all(x in by["1-dars.mp4"]["where"] for x in ("Oʻzbekcha (SRT)", "Русский (SRT)", "Русский (audio)")), by["1-dars.mp4"]["where"])
        skipped = {n: by[n]["reason"] for n in ("3-dars.uz.srt", "izoh.srt", "1-dars.xx.srt", "readme.txt") if by.get(n, {}).get("status") == "skipped"}
        check("unmatched sidecars skipped with a reason", len(skipped) == 4 and "topilmadi" in skipped["3-dars.uz.srt"] and
              "topilmadi" in skipped["izoh.srt"] and "Nomaʼlum" in skipped["1-dars.xx.srt"], json.dumps(skipped, ensure_ascii=False))
        shot(f"sidecar-queue-{BROWSER}")

        end = time.time() + 120
        st = {}
        while time.time() < end:
            st = state(page)
            if st.get("total") and st.get("done", 0) + st.get("failed", 0) == st["total"] and st.get("active", 0) == 0:
                break
            page.wait_for_timeout(500)
        check("2 videos and 5 sidecars uploaded", st.get("done") == 7 and st.get("failed") == 0 and st.get("skipped") == 4, json.dumps(st))
        final = {r["name"]: r for r in rows(page)}
        shot(f"sidecar-queue-done-{BROWSER}")

        # the tracks tab of each video shows what was attached
        vid1 = page.get_attribute("#queue-list li[data-path$='1-dars.mp4']", "data-video-id")
        vid2 = page.get_attribute("#queue-list li[data-path$='2-dars.mp4']", "data-video-id")
        goto(page, f"{BASE}/admin/videos/{vid1}?tab=tracks")
        subs = page.locator("#subtitle-tracks .track").evaluate_all("ls => ls.map(l => l.dataset.language).sort()")
        check("1-dars: uz and ru subtitles attached", subs == ["ru", "uz"], str(subs))
        audio_ok, langs = False, []
        end = time.time() + 90
        while time.time() < end:  # the extra audio is encoded after the video is transcoded
            goto(page, f"{BASE}/admin/videos/{vid1}?tab=tracks")
            langs = page.locator("#audio-tracks .track").evaluate_all(
                "ls => ls.map(l => l.dataset.language + ':' + l.querySelector('.badge:not(.badge-ready), .badge-ready').textContent.trim())")
            if any(x.startswith("ru:") for x in langs) and (not WORKER or page.locator("#audio-tracks .track[data-language=ru] .badge-ready").count()):
                audio_ok = True
                break
            page.wait_for_timeout(3000)
        if WORKER:
            check("1-dars: the ru.m4a became a ready audio language", audio_ok, str(langs))
        else:  # nothing transcodes here: the language is attached and waits for the worker
            check("1-dars: the ru.m4a is attached as an audio language", audio_ok, str(langs))
        shot(f"sidecar-tracks-tab-{BROWSER}")
        goto(page, f"{BASE}/admin/videos/{vid2}?tab=tracks")
        subs2 = page.locator("#subtitle-tracks .track").evaluate_all("ls => ls.map(l => l.dataset.language).sort()")
        check("2-dars: uz (WebVTT) and code-less en subtitles attached", subs2 == ["en", "uz"], str(subs2))

        errs = [e for e in errors if "409" not in e]
        check("no console errors", not errs, "; ".join(errs)[:600] +
              (f" (ignored {shooting['artifacts']} CSP refusals of the screenshot tool's style)" if shooting["artifacts"] else ""))
        results["videos"] = [vid1, vid2]
        results["folder"] = dest_id
        _ = final
        browser.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
