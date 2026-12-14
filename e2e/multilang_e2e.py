"""Phase 13 player e2e: audio languages and subtitles, one browser per run.

  MEDIA_API_KEY=… MEDIA_VIDEO_ID=… E2E_BROWSER=chrome|firefox|webkit [E2E_SHOTS=/shots] \
      python3 e2e/multilang_e2e.py

The video is testdata/sample_multilang.mp4 (audio: uz = 440 Hz tone, ru = 660 Hz tone; an English
mov_text subtitle) with subtitles added through the API: uz (UTF-8, oʻ/gʻ/ʼ), ru (Windows-1251)
and kk (a malicious file). Checks: both menus by keyboard, the audio switch (the played tone is
measured with Web Audio, and the other audio rendition is fetched), subtitles rendered above the
watermark, the malicious markup inert, the choice remembered after a reload, the browser
language as default, and (WebKit) an emulated iPhone in the pseudo fullscreen.
"""

import json
import os
import sys
import time
import urllib.request

from playwright.sync_api import sync_playwright

from e2e_results import record

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
KEY, VIDEO = os.environ["MEDIA_API_KEY"], os.environ["MEDIA_VIDEO_ID"]
SHOTS = os.environ.get("E2E_SHOTS", "")
UZ = "Oʻzbekcha subtitr: gʻalaba va maʼlumot"
RU = "Привет, это русские субтитры"

results = {"browser": BROWSER, "checks": {}}


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)


def embed_url():
    req = urllib.request.Request(f"{BASE}/v1/videos/{VIDEO}/playback-token", data=json.dumps({"viewer_id": "e2e-tomosha"}).encode(),
                                 headers={"Authorization": "Bearer " + KEY, "Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req) as r:  # noqa: S310 -- local test stack
        return json.load(r)["embed_url"]


def ready(page):
    page.wait_for_function("() => window.MSPlayer && MSPlayer.tracks && MSPlayer.tracks.audio().list.length === 2"
                           " && MSPlayer.tracks.subtitles().list.length >= 4", timeout=20000)


def wait_cue(page, text, timeout=15000):
    try:
        page.wait_for_function("(t) => (document.getElementById('player').dataset.cue || '').includes(t)", arg=text, timeout=timeout)
        return True
    except Exception:
        return False


def show_at(page, t):
    page.evaluate("(t) => { const v = MSPlayer.video; v.pause(); v.currentTime = t; }", t)


# Plays the video with sound routed through an analyser (started from a real click, so autoplay
# rules allow it) and returns the dominant frequency in Hz on demand.
SETUP_AUDIO = """() => {
  const v = MSPlayer.video, b = document.createElement('button');
  b.id = 'e2e-sound'; b.textContent = 'sound'; b.style.cssText = 'position:fixed;left:0;bottom:0;z-index:9;width:40px;height:20px';
  b.addEventListener('click', () => {
    b.remove();
    const ctx = new (window.AudioContext || window.webkitAudioContext)();
    const an = ctx.createAnalyser(); an.fftSize = 8192;
    ctx.createMediaElementSource(v).connect(an); an.connect(ctx.destination);
    window.__peak = () => { const d = new Float32Array(an.frequencyBinCount); an.getFloatFrequencyData(d);
      let m = 0; for (let i = 1; i < d.length; i++) if (d[i] > d[m]) m = i; return d[m] > -90 ? m * ctx.sampleRate / an.fftSize : 0; };
    window.__ctx = ctx;
    v.loop = true; v.muted = false; v.volume = 1; ctx.resume().catch(() => {}); v.play().catch(() => {});
  });
  document.body.appendChild(b);
}"""


def peak(page, seconds=1.2):
    vals = []
    end = time.time() + seconds
    while time.time() < end:
        vals.append(page.evaluate("() => window.__peak ? window.__peak() : 0"))
        page.wait_for_timeout(150)
    vals = [v for v in vals if v > 0]
    return sorted(vals)[len(vals) // 2] if vals else 0


def main():
    errors = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        opts = {}
        if BROWSER == "chrome":
            opts = {"channel": "chrome", "args": ["--autoplay-policy=no-user-gesture-required"]}
        elif BROWSER == "firefox":
            opts = {"firefox_user_prefs": {"media.autoplay.default": 0, "media.autoplay.blocking_policy": 0}}
        browser = bt.launch(**opts)
        ctx = browser.new_context(viewport={"width": 960, "height": 540}, locale="en-US")
        page = ctx.new_page()
        shooting = {"on": False, "artifacts": 0}

        def on_console(m):
            if m.type != "error" or m.text.startswith("Failed to load resource"):
                return
            if shooting["on"] and m.text.startswith("Refused to apply a stylesheet"):
                shooting["artifacts"] += 1  # WebKit: the screenshot tool's own <style>, not the app's
                return
            errors.append(m.text)
        page.on("console", on_console)

        def shot(pg, name):
            shooting["on"] = True
            pg.screenshot(path=os.path.join(SHOTS, name))
            pg.wait_for_timeout(300)
            shooting["on"] = False
        page.on("pageerror", lambda e: errors.append(str(e)))
        audio_hits = []
        page.on("response", lambda r: "/audio/" in r.url and audio_hits.append((r.url.split("/audio/")[1].split("/")[0], r.status)))
        page.on("response", lambda r: r.status >= 400 and "favicon" not in r.url and errors.append(f"HTTP {r.status} {r.url}"))
        url = embed_url()
        page.goto(url)
        ready(page)
        page.evaluate("""() => { window.__frags = []; MSPlayer.hls().on(Hls.Events.FRAG_BUFFERED, (e, d) =>
            __frags.push({type: d.frag.type, url: d.frag.url, at: performance.now()})); }""")
        a = page.evaluate("() => MSPlayer.tracks.audio()")
        check("two audio languages listed by their own names", [t["label"] for t in a["list"]] == ["Oʻzbekcha", "Русский"], json.dumps(a, ensure_ascii=False))
        check("default audio = the video's default (uz)", page.get_attribute("#player", "data-audio-lang") == "uz")
        check("subtitles off by default", page.get_attribute("#player", "data-subs-lang") == "off")

        # ---- audio menu by keyboard ----------------------------------------------------------
        page.focus("#audio-btn")
        page.keyboard.press("ArrowDown")
        page.wait_for_selector("#audio-menu:not([hidden])")
        focused = page.evaluate("() => document.activeElement.textContent")
        items = page.locator("#audio-menu [role=menuitemradio]").all_inner_texts()
        check("audio menu opens with the keyboard, focus on the current language", focused == "Oʻzbekcha" and items == ["Oʻzbekcha", "Русский"],
              f"{focused} {items}")
        if SHOTS:
            page.wait_for_timeout(400)
            shot(page, f"player-audio-menu-{BROWSER}.png")
        page.keyboard.press("Escape")
        check("Escape closes the menu and returns focus", page.locator("#audio-menu").is_hidden() and
              page.evaluate("() => document.activeElement.id") == "audio-btn")

        # ---- the audible switch ---------------------------------------------------------------
        page.evaluate(SETUP_AUDIO)
        page.click("#e2e-sound")
        page.wait_for_function("() => MSPlayer.video.currentTime > 0.6", timeout=15000)
        f_uz = peak(page)
        page.focus("#audio-btn")
        page.keyboard.press("ArrowDown")
        page.keyboard.press("ArrowDown")
        page.keyboard.press("Enter")
        switched = page.evaluate("() => [document.getElementById('player').dataset.audioLang, MSPlayer.hls().audioTrack]")
        switch_at = page.evaluate("() => performance.now()")
        page.wait_for_timeout(2500)
        f_ru = peak(page)
        t1 = page.evaluate("() => MSPlayer.video.currentTime")
        page.wait_for_timeout(800)
        t2 = page.evaluate("() => MSPlayer.video.currentTime")
        dirs = {d for d, st in audio_hits if st == 200}
        check("menu switches the audio track (hls.js and data-audio-lang)", switched == ["ru", 1], str(switched))
        check("both audio renditions were fetched (200)", len(dirs) == 2, str(sorted(dirs)))
        check("playback continues after the switch", t2 > t1, f"{t1:.2f} → {t2:.2f}")
        ru_dir = page.evaluate("() => MSPlayer.hls().audioTracks[1].url.split('/audio/')[1].split('/')[0]")
        after = page.evaluate("(t) => __frags.filter(f => f.type === 'audio' && f.at > t).map(f => f.url.split('/audio/')[1].split('/')[0])", switch_at)
        check("after the switch the audio buffer is fed from the ru rendition", after and all(d == ru_dir for d in after), f"{ru_dir}: {after}")
        state = page.evaluate("() => window.__ctx ? __ctx.state : 'none'")
        if state == "running":
            check("the tone changes: uz 440 Hz → ru 660 Hz", abs(f_uz - 440) < 25 and abs(f_ru - 660) < 25, f"{f_uz:.0f} Hz → {f_ru:.0f} Hz")
        else:
            results["not_measurable"] = f"Web Audio context {state}: no audio device in this headless browser; tone checked in the other browsers"
            print(f"# n/a  [{BROWSER}] tone change not measurable (AudioContext {state})", file=sys.stderr, flush=True)
        page.evaluate("() => { MSPlayer.video.pause(); MSPlayer.video.muted = true; }")

        # ---- subtitles ------------------------------------------------------------------------
        page.click("#subs-btn")
        labels = page.locator("#subs-menu [role=menuitemradio]").all_inner_texts()
        check("subtitle menu: off + every language", labels[:1] == [{"en-US": "Off"}["en-US"]] and set(labels[1:]) >= {"English", "Oʻzbekcha", "Русский", "Қазақша"}, str(labels))
        page.click("#subs-menu [role=menuitemradio]:has-text('Oʻzbekcha')")
        show_at(page, 1.0)
        check("Uzbek (UTF-8) cue with oʻ/gʻ/ʼ rendered", wait_cue(page, UZ), page.get_attribute("#player", "data-cue") or "")
        z = page.evaluate("""() => { const c = document.querySelector('.cues'), w = document.querySelector('.wm'), r = c.getBoundingClientRect();
            return {cue: +getComputedStyle(c).zIndex, wm: w ? +getComputedStyle(w).zIndex : -1, visible: !c.hidden && r.height > 0 && r.bottom <= innerHeight}; }""")
        check("subtitles drawn above the watermark", z["cue"] > z["wm"] >= 0 and z["visible"], str(z))
        check("native cue rendering hidden (no double text)", page.evaluate(
            "() => Array.from(MSPlayer.video.textTracks).every(t => t.mode !== 'showing')"))
        if SHOTS:
            page.evaluate("() => { const w = document.querySelector('.wm'), c = document.querySelector('.cues').getBoundingClientRect();"
                          " w.style.transition = 'none'; w.style.top = (c.top + 4) + 'px'; w.style.left = (c.left + 30) + 'px'; }")
            shot(page, f"player-subtitles-uz-{BROWSER}.png")
        page.evaluate("() => MSPlayer.tracks.setSubtitles('ru')")
        show_at(page, 1.2)
        check("Russian (Windows-1251) cue decoded", wait_cue(page, RU), page.get_attribute("#player", "data-cue") or "")
        page.evaluate("() => MSPlayer.tracks.setSubtitles('kk')")
        show_at(page, 2.0)
        ok = wait_cue(page, "Qazaq ok")
        inert = page.evaluate("""() => ({xss: window.__xss === undefined,
            tags: document.querySelectorAll('.cues script, .cues img, .cues iframe').length, bold: document.querySelectorAll('.cues b').length})""")
        check("malicious subtitle is inert (no script/img/iframe, only <b>)", ok and inert["xss"] and inert["tags"] == 0 and inert["bold"] == 1, str(inert))

        # ---- remembered choice ----------------------------------------------------------------
        page.reload()
        ready(page)
        page.wait_for_timeout(500)
        check("choice remembered after reload (ru audio, kk subtitles)",
              page.get_attribute("#player", "data-audio-lang") == "ru" and page.get_attribute("#player", "data-subs-lang") == "kk",
              f"{page.get_attribute('#player', 'data-audio-lang')} / {page.get_attribute('#player', 'data-subs-lang')}")

        # ---- browser language as default --------------------------------------------------------
        rctx = browser.new_context(viewport={"width": 960, "height": 540}, locale="ru-RU")
        rp = rctx.new_page()
        rp.goto(url)
        ready(rp)
        rp.wait_for_timeout(500)
        check("Russian browser gets Russian audio by default", rp.get_attribute("#player", "data-audio-lang") == "ru" and
              rp.locator("#audio-btn").get_attribute("aria-label").startswith("Язык аудио"), rp.locator("#audio-btn").get_attribute("aria-label"))
        rctx.close()

        # ---- iPhone (WebKit): pseudo fullscreen keeps subtitles visible ----------------------------
        if BROWSER == "webkit":
            ictx = browser.new_context(**p.devices["iPhone 13"])
            ip = ictx.new_page()
            ip.on("pageerror", lambda e: errors.append("iphone: " + str(e)))
            ip.on("console", on_console)
            ip.goto(url)
            ready(ip)
            check("iPhone uses the pseudo fullscreen", ip.evaluate("() => MSPlayer.fullscreenMode") == "pseudo")
            ip.tap("#subs-btn")
            ip.tap("#subs-menu [role=menuitemradio]:has-text('Oʻzbekcha')")
            ip.tap("#fs")
            ip.wait_for_function("() => document.getElementById('player').classList.contains('pseudo-fs')")
            show_at(ip, 1.0)
            shown = wait_cue(ip, UZ)
            geo = ip.evaluate("""() => { const c = document.querySelector('.cues').getBoundingClientRect(), pl = document.getElementById('player').getBoundingClientRect();
                return {cueTop: c.top, cueBottom: c.bottom, h: innerHeight, playerH: pl.height, z: +getComputedStyle(document.querySelector('.cues')).zIndex}; }""")
            check("iPhone pseudo fullscreen: subtitle visible on screen above the watermark",
                  shown and 0 < geo["cueTop"] < geo["cueBottom"] <= geo["h"] and geo["playerH"] >= geo["h"] - 1 and geo["z"] == 3, str(geo))
            if SHOTS:
                shooting["on"] = True
                ip.screenshot(path=os.path.join(SHOTS, "player-iphone-fullscreen-subtitles-webkit.png"))
                ip.wait_for_timeout(300)
                shooting["on"] = False
            ictx.close()

        errs = [e for e in errors if "favicon" not in e]
        check("no console errors", not errs, "; ".join(errs)[:500] +
              (f" (ignored {shooting['artifacts']} CSP refusals of the screenshot tool's style)" if shooting["artifacts"] else ""))
        browser.close()
    print(json.dumps(results, indent=1, ensure_ascii=False))
    sys.exit(0 if all(c["ok"] for c in results["checks"].values()) else 1)


if __name__ == "__main__":
    main()
