"""Browser end-to-end test of the compatibility player host (Phase 14, decisions D7/D8) and of
the IFrame API demo page (examples/kinescope-client/iframe-demo.html).

For one browser (E2E_BROWSER=chrome|firefox|webkit) and the tenant switch state the caller set
(E2E_SWITCH=on|off, compat_tokenless_embed), it opens three videos — privacy "anywhere", a domain
list (lms.allowed.test) and "nowhere" — three ways: directly, in an iframe on
https://lms.allowed.test and in an iframe on https://evil.test, and checks that each plays or is
refused exactly as decided:
  switch off: nothing plays (no signed token);
  switch on:  anywhere → plays everywhere; domain list → only in the iframe on the allowed domain;
              nowhere → never.
With the switch on it also drives the demo page through the IFrame API (create, play, pause,
seekTo, volume, rate, quality list, events, destroy) and checks auto-connect.

Origins are public HTTPS names intercepted by Playwright: https://player.compat.test is proxied
to the player host (PLAYER_UPSTREAM; /hls/ to HLS_UPSTREAM, the nginx that serves signed media);
the customer pages are served from memory. Request headers (Referer, Sec-Fetch-*) are passed on.

  E2E_BROWSER=chrome E2E_SWITCH=on PLAYER_UPSTREAM=http://127.0.0.4:18080 \
  HLS_UPSTREAM=http://localhost:8000 E2E_VIDEOS='{"anywhere":"…","domains":"…","nowhere":"…"}' \
      python e2e/compat_player_e2e.py
"""

import json
import os
import sys
import time

from playwright.sync_api import sync_playwright

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
SWITCH = os.environ.get("E2E_SWITCH", "on") == "on"
PLAYER_UP = os.environ["PLAYER_UPSTREAM"].rstrip("/")
HLS_UP = os.environ["HLS_UPSTREAM"].rstrip("/")
VIDEOS = json.loads(os.environ["E2E_VIDEOS"])
SHOTS = os.environ.get("E2E_SHOTS", "")
PLAYER = "https://player.compat.test"
ALLOWED = "https://lms.allowed.test"
EVIL = "https://evil.test"
DEMO = open(os.path.join(os.path.dirname(__file__), "..", "examples", "kinescope-client", "iframe-demo.html")).read()


def proxy(route):
    req = route.request
    path = req.url[len(PLAYER):]
    upstream = (HLS_UP if path.startswith("/hls/") else PLAYER_UP) + path
    headers = {k: v for k, v in req.all_headers().items() if k.lower() not in ("host", "connection")}
    try:
        route.fulfill(response=route.fetch(url=upstream, headers=headers, max_redirects=0))
    except Exception:
        try:
            route.abort()
        except Exception:
            pass


def frame_page(video):
    return (f'<!doctype html><meta charset="utf-8"><title>lesson</title>'
            f'<iframe id="f" src="{PLAYER}/embed/{video}" width="640" height="360" '
            f'allow="autoplay; fullscreen; picture-in-picture; encrypted-media"></iframe>')


def auto_page(video):
    return (f'<!doctype html><meta charset="utf-8"><title>auto</title>'
            f'<iframe id="auto1" src="{PLAYER}/embed/{video}?enableIframeApi" width="480" height="270" allow="autoplay"></iframe>'
            f'<script>window.calls=0;window.onKinescopeIframeAPIReady=function(f){{window.calls++;window.factoryOk=!!f.create;}};</script>'
            f'<script src="{PLAYER}/latest/iframe.player.js?auto"></script>')


def customer(route):
    url = route.request.url
    if "/demo" in url:
        body = DEMO
    elif "/auto/" in url:
        body = auto_page(url.rsplit("/", 1)[1])
    else:
        body = frame_page(url.rsplit("/", 1)[1])
    route.fulfill(status=200, content_type="text/html; charset=utf-8", body=body)


PLAY_JS = """async () => {
  const v = document.querySelector('#player video');
  if (!v) return {player: false};
  v.muted = true;
  try { await v.play(); } catch (e) {}
  const t0 = Date.now();
  while (Date.now() - t0 < 20000) {
    if (v.currentTime > 0.3 && v.readyState >= 2) return {player: true, playing: true, t: v.currentTime};
    await new Promise(r => setTimeout(r, 200));
  }
  return {player: true, playing: false, t: v.currentTime, err: v.error && v.error.code};
}"""


def plays_in(frame):
    try:
        frame.wait_for_selector("#player video", state="attached", timeout=8000)
    except Exception:
        return False
    r = frame.evaluate(PLAY_JS)
    return bool(r.get("playing"))


def check_matrix(page, results):
    allowed_domains = {"anywhere": True, "domains": True, "nowhere": False}
    for privacy, vid in VIDEOS.items():
        for where in ("direct", "allowed iframe", "evil iframe"):
            if not SWITCH:
                want = False
            elif privacy == "anywhere":
                want = True
            elif privacy == "domains":
                want = where == "allowed iframe"
            else:
                want = False
            if where == "direct":
                resp = page.goto(f"{PLAYER}/{vid}")
                got = resp.status == 200 and plays_in(page.main_frame)
            else:
                origin = ALLOWED if where == "allowed iframe" else EVIL
                page.goto(f"{origin}/lesson/{vid}")
                page.wait_for_timeout(1500)
                fr = next((f for f in page.frames if f.url.startswith(PLAYER)), None)
                got = fr is not None and plays_in(fr)
            ok = got == want
            results.append({"case": f"switch={'on' if SWITCH else 'off'} privacy={privacy} {where}", "want": want, "got": got, "ok": ok})
            if SHOTS and where != "direct":
                page.screenshot(path=os.path.join(SHOTS, f"compat-{BROWSER}-{'on' if SWITCH else 'off'}-{privacy}-{where.replace(' ', '-')}.png"))
    _ = allowed_domains


def check_iframe_api(page, results):
    vid = VIDEOS["anywhere"]
    page.goto(f"{ALLOWED}/demo?script={PLAYER}/latest/iframe.player.js&video={PLAYER}/{vid}")
    page.wait_for_function("window.demo && (window.demo.ready || window.demo.errors.length)", timeout=20000)
    out = page.evaluate("""async () => {
      const p = window.player, E = p.Events, r = {};
      const wait = (name, ms) => new Promise(res => { const t = setTimeout(() => res(false), ms); p.once(name, () => { clearTimeout(t); res(true); }); });
      const playing = wait(E.Playing, 20000);
      await p.play();
      r.playingEvent = await playing;
      await new Promise(res => setTimeout(res, 1500));
      r.time = await p.getCurrentTime();
      r.duration = await p.getDuration();
      const paused = wait(E.Pause, 5000);
      await p.pause();
      r.pauseEvent = await paused;
      r.isPaused = await p.isPaused();
      const seeked = wait(E.Seeked, 8000);
      await p.seekTo(3);
      r.seekedEvent = await seeked;
      r.afterSeek = await p.getCurrentTime();
      await p.setVolume(0.5);
      r.volume = await p.getVolume();
      r.muted = await p.isMuted();
      const rate = wait(E.PlaybackRateChange, 5000);
      await p.setPlaybackRate(1.5);
      r.rateEvent = await rate;
      r.rate = await p.getPlaybackRate();
      r.qualities = await p.getVideoQualityList();
      r.quality = await p.getVideoQuality();
      r.item = await p.getPlaylistItem();
      try { await p.setPip(true); r.pipRejected = false; } catch (e) { r.pipRejected = true; }
      const destroyed = wait(E.Destroy, 5000);
      await p.destroy();
      r.destroyEvent = await destroyed;
      r.iframeGone = !document.querySelector('iframe');
      r.events = window.demo.events.filter((v, i, a) => a.indexOf(v) === i);
      r.created = window.demo.created;
      return r;
    }""")
    checks = {
        "create + Playing event": out["playingEvent"] and "Loaded" in out["events"] and "Play" in out["events"],
        "getCurrentTime advances": out["time"] > 0.3,
        "getDuration": out["duration"] > 1,
        "pause + Pause event + isPaused": out["pauseEvent"] and out["isPaused"],
        "seekTo + Seeked": out["seekedEvent"] and abs(out["afterSeek"] - 3) < 1.5,
        "volume": abs(out["volume"] - 0.5) < 0.01 and out["muted"],
        "playback rate + event": out["rateEvent"] and abs(out["rate"] - 1.5) < 0.01,
        "quality list": out["qualities"][0] == "auto" and len(out["qualities"]) >= 2 and out["quality"] in out["qualities"],
        "playlist item": out["item"].get("id") == vid,
        "PiP refused": out["pipRejected"],
        "destroy + Destroy + iframe removed": out["destroyEvent"] and out["iframeGone"],
        "factory Created": out["created"] == 1,
    }
    for k, v in checks.items():
        results.append({"case": "iframe api: " + k, "want": True, "got": bool(v), "ok": bool(v)})
    # fragment parameters through the URL: seek=2&duration=2 starts at 2 s and stops by 4 s
    page.goto(f"{PLAYER}/embed/{vid}?seek=2&duration=2&muted=1")
    frag = page.evaluate("""async () => {
      const v = document.querySelector('#player video');
      await new Promise(r => v.readyState >= 1 ? r() : v.addEventListener('loadedmetadata', r, {once: true}));
      await new Promise(r => setTimeout(r, 500));
      const start = v.currentTime;
      v.muted = true; try { await v.play(); } catch (e) {}
      await new Promise(r => setTimeout(r, 5000));
      return {start, end: v.currentTime, paused: v.paused};
    }""")
    ok = frag["start"] >= 1.5 and frag["end"] <= 4.6 and frag["paused"]
    results.append({"case": f"fragment seek/duration {frag}", "want": True, "got": ok, "ok": ok})
    # auto-connect
    page.goto(f"{ALLOWED}/auto/{vid}")
    try:
        page.wait_for_function("window.calls >= 1", timeout=20000)
        ok = page.evaluate("window.factoryOk === true")
    except Exception:
        ok = False
    results.append({"case": "auto-connect (?auto + ?enableIframeApi)", "want": True, "got": ok, "ok": ok})


def main():
    results = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        opts = {}
        if BROWSER == "chrome":
            opts = {"channel": "chrome", "args": ["--autoplay-policy=no-user-gesture-required"]}
        elif BROWSER == "firefox":
            opts = {"firefox_user_prefs": {"media.autoplay.default": 0, "media.autoplay.blocking_policy": 0}}
        browser = bt.launch(**opts)
        ctx = browser.new_context(ignore_https_errors=True)
        ctx.route(PLAYER + "/**", proxy)
        ctx.route(ALLOWED + "/**", customer)
        ctx.route(EVIL + "/**", customer)
        page = ctx.new_page()
        check_matrix(page, results)
        if SWITCH:
            check_iframe_api(page, results)
        browser.close()
    bad = [r for r in results if not r["ok"]]
    for r in results:
        print(("ok   " if r["ok"] else "FAIL ") + BROWSER + " " + r["case"] + f" (want {r['want']}, got {r['got']})")
    print(json.dumps({"browser": BROWSER, "switch": SWITCH, "checks": len(results), "failed": len(bad)}))
    sys.exit(1 if bad else 0)


if __name__ == "__main__":
    main()
