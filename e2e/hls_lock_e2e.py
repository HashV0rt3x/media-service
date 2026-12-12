"""Browser e2e of the HLS origin lock and the player's link refresh (Phase 18, ADR 0018).

Run by e2e/run_lock_stack.sh (isolated stack: the real nginx with TLS, HLS_LINK_TTL=30s) once per
browser (E2E_BROWSER = chrome | firefox | webkit). The browser talks to nginx directly, so the
Fetch Metadata headers nginx checks are the browser's own.

With the tenant's lock ON:
  1. the embed page plays past two link refreshes, every link locked, no request refused;
  2. a link minted a moment ago by an embed page: fetched by that page 200, opened directly in a
     tab (master playlist, poster) 403;
  3. the same link in hls.js and fetch() on another origin: 403;
  4. the compatibility player page without a token plays past a refresh (its page token);
  5. with hls.js blocked, in a browser that plays HLS itself (recent Chrome; WebKit builds that
     do): the native path renews its source at the current position and plays on;
  6. every /hls/ request answered 403, as nginx answers a client the lock does not let through
     (the iPhone risk): the player renews its link once, then shows a message and reports one
     event (hls.js; and the native path where the browser has it). run_lock_stack.sh checks the
     api logged one line per report, without links or tokens.
With the lock OFF everything plays as before: the embed page and the token-less compatibility
page (past a refresh, open links), the direct link (200) and another origin (200).

The links in 2, 3 are checked while they are valid (their expiry is checked after the last
request), so a 403 is the lock and not the link's age. The clip is short and hls.js would load
all of it at once (its buffer goal grows to 600 s for a low bitrate), so the pages that play get
a forward buffer of a few seconds: the player keeps loading as it does in a long lesson, and
every request after the link's renewal point goes through the refresh.

Prints one JSON object; exit status 1 if a check failed.
"""

import http.server
import json
import os
import re
import subprocess
import sys
import threading
import time
import urllib.parse
import urllib.request

from playwright.sync_api import sync_playwright

BASE = os.environ["MEDIA_BASE_URL"].rstrip("/")            # https://localhost:<port>
COMPAT = os.environ["COMPAT_PLAYER_URL"].rstrip("/")       # https://127.0.0.1:<port>
KEY = os.environ["MEDIA_API_KEY"]
VIDEO = os.environ["MEDIA_VIDEO_ID"]
TENANT = os.environ["E2E_TENANT"]
BROWSER = os.environ.get("E2E_BROWSER", "chrome")
PREFIX = re.compile(r"/hls/[A-Za-z0-9_-]+/\d+(?:/[la])?/[0-9a-f-]{36}")

STATE = """() => { const v = document.querySelector('#player video'); const P = window.MSPlayer || {};
  const l = P.link ? P.link() : {}; const m = document.getElementById('msg');
  return { t: v ? v.currentTime : 0, refreshes: l.refreshes || 0, prefix: l.prefix || '', dead: !!l.dead,
           engine: P.hls && P.hls() ? 'hls.js' : 'native', msg: m && !m.hidden ? m.textContent : null,
           page: !!document.getElementById('player').dataset.page }; }"""
PLAY = "() => { const v = document.querySelector('#player video'); v.muted = true; return v.play().catch(e => String(e)); }"
# Wraps window.Hls when hls.min.js defines it: every player gets an 8-second forward buffer.
SHORT_BUFFER = """(() => { let H;
  Object.defineProperty(window, 'Hls', { configurable: true, get: () => H, set: (v) => {
    H = typeof v !== 'function' ? v : class extends v {
      constructor(c) { super(Object.assign({}, c, { maxBufferLength: 8, maxMaxBufferLength: 8 })); } }; } }); })()"""


def mediactl(*args):
    subprocess.run(["mediactl", *args], check=True, capture_output=True)


def set_lock(on):
    mediactl("tenant", "set-hls-lock", "--id", TENANT, "--on" if on else "--off")


def set_tokenless(on):
    mediactl("tenant", "set-compat", "--id", TENANT, *(["--tokenless-embed"] if on else []))


def embed_url():
    req = urllib.request.Request(f"{BASE}/v1/videos/{VIDEO}/playback-token",
                                 data=json.dumps({"viewer_id": "lock-e2e", "ttl_seconds": 900}).encode(),
                                 headers={"Authorization": "Bearer " + KEY, "Content-Type": "application/json"},
                                 method="POST")
    with urllib.request.urlopen(req) as r:  # SSL_CERT_FILE trusts the stack's certificate
        return json.load(r)["embed_url"]


def watch(page):
    """Records every /hls/ response and every player event request of the page."""
    log = {"hls": [], "events": 0}

    def on_response(resp):
        path = urllib.parse.urlparse(resp.url).path
        if path.startswith("/hls/"):
            m = PREFIX.match(path)
            log["hls"].append({"status": resp.status, "prefix": m.group(0) if m else "", "file": path.rsplit("/", 1)[-1]})

    def on_request(req):
        if req.url.endswith("/event"):
            log["events"] += 1

    page.on("response", on_response)
    page.on("request", on_request)
    return log


OK = {200, 206}  # native players ask for byte ranges


def play(page, url, refreshes, lock, budget):
    """Plays url until the player renewed its link `refreshes` times and a segment came with the
    newest link; checks the links follow the lock and nothing was refused."""
    log = watch(page)
    page.add_init_script(SHORT_BUFFER)
    page.goto(url)
    page.wait_for_selector("#player video", state="attached", timeout=15000)
    page.evaluate(PLAY)
    deadline = time.time() + budget
    st = page.evaluate(STATE)
    while time.time() < deadline:
        st = page.evaluate(STATE)
        fresh = any(e["prefix"] == st["prefix"] and e["status"] in OK and e["file"].endswith(".m4s") for e in log["hls"])
        if st["refreshes"] >= refreshes and fresh or st["msg"]:
            break
        time.sleep(1)
    prefixes = {e["prefix"] for e in log["hls"] if e["status"] in OK}
    statuses = {}
    for e in log["hls"]:
        statuses[e["status"]] = statuses.get(e["status"], 0) + 1
    mark = "/l/" if lock else ""
    res = {"url": url.split("?")[0], "state": st, "statuses": statuses, "links": len(prefixes), "events": log["events"],
           "requests": len(log["hls"])}
    res["ok"] = (st["refreshes"] >= refreshes and st["msg"] is None and not st["dead"] and set(statuses) <= OK
                 and len(prefixes) >= refreshes + 1 and st["t"] > 5 and log["events"] == 0
                 and all(("/l/" in p) == bool(mark) and "/a/" not in p for p in prefixes))
    return res


def open_directly(ctx, url):
    """Status of url opened in its own tab (a playlist may become a download: still answered)."""
    p = ctx.new_page()
    try:
        with p.expect_response(lambda r: r.url == url, timeout=15000) as info:
            try:
                p.goto(url, timeout=15000)
            except Exception:  # noqa: BLE001 -- a download, or the browser offering to save the playlist
                pass
        return info.value.status
    except Exception as e:  # noqa: BLE001
        return "no response: " + str(e)[:120]
    finally:
        p.close()


EVIL = """<!doctype html><meta charset="utf-8"><title>other origin</title><video id="v" muted></video>
<script src="%(base)s/embed/assets/hls.min.js"></script>
<script>
var src = new URLSearchParams(location.search).get("src");
window.result = {};
fetch(src).then(function (r) { window.result.fetch = r.status; }, function (e) { window.result.fetch = "error " + e; });
var h = new Hls();
h.on(Hls.Events.ERROR, function (e, d) { if (d.fatal) window.result.hls = (d.response && d.response.code) || d.details; });
h.on(Hls.Events.MANIFEST_PARSED, function () { window.result.hls = 200; });
h.loadSource(src);
h.attachMedia(document.getElementById("v"));
</script>"""


def serve_other_origin():
    """A page on another local origin (http://127.0.0.1:<port>): local, so Chrome's Local Network
    Access does not get in the way, and cross-site to the media origin."""
    body = (EVIL % {"base": BASE}).encode()

    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):  # noqa: N802
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *a):
            pass

    srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return f"http://127.0.0.1:{srv.server_address[1]}/other.html"


def other_origin(ctx, other, master):
    p = ctx.new_page()
    p.goto(other + "?src=" + urllib.parse.quote(master, safe=""))
    deadline = time.time() + 15
    r = {}
    while time.time() < deadline:
        r = p.evaluate("() => window.result || {}")
        if "fetch" in r and "hls" in r:
            break
        time.sleep(0.5)
    p.close()
    return r


REFUSED_MSG = "could not be played"  # the English message (the browsers run with en-US)


def refused(page, url, native):
    """Every /hls/ request refused: one renewal and retry, then the message and exactly one event,
    which holds no link (the page's credential authenticates it, as for a refresh)."""
    links, events, statuses, masters = set(), [], [], []

    def on_request(req):
        path = urllib.parse.urlparse(req.url).path
        if path.startswith("/hls/"):
            m = PREFIX.match(path)
            if m:
                links.add(m.group(0).split("/")[2])
            if path.endswith("/master.m3u8"):
                masters.append(path)
        elif path.endswith("/event"):
            events.append(req.post_data or "")

    def on_response(resp):
        if urllib.parse.urlparse(resp.url).path.endswith("/event"):
            statuses.append(resp.status)

    page.on("request", on_request)
    page.on("response", on_response)
    page.route("**/hls/**", lambda r: r.fulfill(status=403, headers={"Access-Control-Allow-Origin": "*"}, body="refused"))
    if native:
        page.route("**/hls.min.js*", lambda r: r.abort())
    page.goto(url)
    page.wait_for_selector("#player video", state="attached", timeout=15000)
    page.evaluate(PLAY)
    deadline = time.time() + 30
    st = page.evaluate(STATE)
    while time.time() < deadline and not st["msg"]:
        time.sleep(0.5)
        st = page.evaluate(STATE)
    time.sleep(3)  # a second report would follow at once
    st = page.evaluate(STATE)
    bodies = []
    for b in events:
        try:
            bodies.append(json.loads(b))
        except ValueError:
            bodies.append({"unparsed": b[:80]})
    ev = bodies[0] if len(bodies) == 1 else {}
    engine = "native" if native else "hls.js"
    # A renewal within the same second as the page's link signs the same link: count the master
    # playlist requests (the first one and the retry), not distinct links.
    res = {"msg": st["msg"], "refreshes": st["refreshes"], "engine": st["engine"], "masters": len(masters),
           "events": [{k: v for k, v in b.items() if k not in ("token", "page")} for b in bodies],
           "event_status": statuses}
    res["ok"] = (st["msg"] is not None and REFUSED_MSG in st["msg"] and st["refreshes"] == 1 and not st["dead"]
                 and st["engine"] == engine and len(masters) >= 2 and statuses == [204]
                 and ev.get("event") == "playback_refused" and ev.get("engine") == engine
                 and set(ev) <= {"event", "engine", "detail", "token", "page"}
                 and "/hls/" not in events[0] and not any(t in events[0] for t in links))
    return res


def link_checks(ctx, other, lock):
    """A link minted a moment ago by an embed page: fetched by that page (same origin, allowed in
    both modes), opened directly and used by another origin (403 with the lock, 200 without)."""
    page = ctx.new_page()
    page.goto(embed_url())
    src = urllib.parse.urljoin(page.url, page.get_attribute("#player", "data-src"))
    link = src.rsplit("/", 1)[0]
    exp = int(PREFIX.search(link).group(0).split("/")[3])
    own = page.evaluate("u => fetch(u).then(r => r.status, e => 'error ' + e)", src)
    page.close()
    direct = {"own": own, "master": open_directly(ctx, src), "poster": open_directly(ctx, link + "/poster.jpg")}
    cross = other_origin(ctx, other, src)
    valid = time.time() < exp - 1
    want = 403 if lock else 200
    direct["ok"] = valid and own == 200 and direct["master"] == want and direct["poster"] == want
    cross["ok"] = valid and cross.get("fetch") == want and cross.get("hls") == want
    direct["link_valid_throughout"] = valid
    return direct, cross


def main():
    other = serve_other_origin()
    out = {"browser": BROWSER}
    with sync_playwright() as pw:
        launch = {"chrome": lambda: pw.chromium.launch(channel="chrome"), "firefox": pw.firefox.launch,
                  "webkit": pw.webkit.launch}[BROWSER]
        browser = launch()
        ctx = browser.new_context(ignore_https_errors=True, viewport={"width": 1280, "height": 720})

        # ---- lock on --------------------------------------------------------------------------
        set_lock(True)
        set_tokenless(False)
        page = ctx.new_page()
        out["on_embed"] = play(page, embed_url(), 2, True, 120)
        page.close()
        out["on_direct"], out["on_other"] = link_checks(ctx, other, True)

        set_tokenless(True)
        page = ctx.new_page()
        out["on_compat"] = play(page, f"{COMPAT}/embed/{VIDEO}", 1, True, 90)
        out["on_compat"]["ok"] = out["on_compat"]["ok"] and out["on_compat"]["state"]["page"]
        page.close()
        set_tokenless(False)

        page = ctx.new_page()
        out["on_refused"] = refused(page, embed_url(), False)
        page.close()

        # The native path (iOS before 17.1): hls.js blocked, where the browser plays HLS itself.
        page = ctx.new_page()
        native = page.evaluate("() => document.createElement('video').canPlayType('application/vnd.apple.mpegurl')")
        if native:
            page.route("**/hls.min.js*", lambda r: r.abort())
            out["on_native"] = play(page, embed_url(), 2, True, 120)
            out["on_native"]["ok"] = out["on_native"]["ok"] and out["on_native"]["state"]["engine"] == "native"
            page.close()
            page = ctx.new_page()
            out["on_native_refused"] = refused(page, embed_url(), True)
        else:
            out["on_native"] = {"skipped": "this browser build does not play HLS itself", "ok": True}
        page.close()

        # ---- lock off: as before ---------------------------------------------------------------
        set_lock(False)
        page = ctx.new_page()
        out["off_embed"] = play(page, embed_url(), 1, False, 90)
        page.close()
        out["off_direct"], out["off_other"] = link_checks(ctx, other, False)
        set_tokenless(True)
        page = ctx.new_page()
        out["off_compat"] = play(page, f"{COMPAT}/embed/{VIDEO}", 1, False, 90)
        out["off_compat"]["ok"] = out["off_compat"]["ok"] and out["off_compat"]["state"]["page"]
        page.close()
        set_tokenless(False)
        browser.close()

    out["ok"] = all(v.get("ok") for v in out.values() if isinstance(v, dict))
    print(json.dumps(out, indent=2))
    return 0 if out["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
