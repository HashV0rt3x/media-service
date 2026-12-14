"""Oqim admin e2e (Phase 19), one browser per run, against the isolated stack:

  e2e/run_admin_stack.sh e2e/oqim_e2e.py

Fonts: Inter (400, 500, 600) and Space Grotesk (600) come from the panel itself, and the Uzbek
probe texts "Oʻzbekiston, gʻalaba" (ʻ U+02BB) and "Maʼlumotlar" (ʼ U+02BC) are drawn with them
without any fallback font. Each character is measured with the web font followed by each of three
fallbacks (monospace, serif and the other web font), as a signature of its advance in the page
and its canvas ink box (advance, ascent, descent, left, right): equal signatures mean the web font
drew it. A control measures the three fallbacks alone, which must not all be equal for any
character, so that a fallback would show (the two generics can draw ʻ with the same system font,
and WebKit's ʼ there is within 0.05 px of Space Grotesk's in advance, not in ink).
Chromium also reports the fonts that drew the text (CDP CSS.getPlatformFontsForNode).

Sidebar: 232 px, 76 px collapsed; the state is ui_prefs.sidebar_collapsed, so it survives a
reload and shows in a second browser context, and the previous release's admin_sb cookie is
removed once it is saved. A 400 for the key (the server rolled back to the previous release) is
ignored without an error and the cookie keeps the state instead. On a phone the bar opens the
drawer with the full sidebar.
Sign-in (LoginGlass): signed-out pages are dark whatever the browser's colour scheme; the card is
blurred, and solid with reduced transparency (emulated in Chromium only). The 2FA code: six boxes
show the one real field (typing, Backspace, pasting "123 456", no letters, no 7th digit), the current
box carries the focus ring, a wrong code is refused, "Back" ends the password-only session, and the
right code typed on the keyboard signs in. Without JavaScript the plain field is shown and works.
Keyboard focus: Tab from the top of four pages (light and dark) reaches the skip link first, and
every stop is on screen with a ring of 2 px or more at 3:1 against what is around it (WebKit
uses Alt+Tab: its Tab skips links). Reduced motion: nothing transitions or animates on Overview
and Videos and a stat card does not lift; without the preference the panel moves (the control).
A new API key's copy button: copied, the label and its live region say so, the button changes
(AA in light and dark); refused, they say so and the key is selected for Ctrl+C.
No request leaves the panel's origin.
"""

import base64
import hashlib
import hmac
import json
import re
import struct
import sys
import time
import urllib.parse

from playwright.sync_api import sync_playwright

from finder_e2e import BASE, BROWSER, EDITOR, PASSWORD, VIEWER, check, login, results, wait_js

PROBES = ["Oʻzbekiston, gʻalaba", "Maʼlumotlar"]
FACES = [("Inter", 400), ("Inter", 500), ("Inter", 600), ("Space Grotesk", 600)]

MEASURE = """async ([probes, faces]) => {
  const box = document.createElement('div');
  box.style.position = 'absolute'; box.style.left = '-10000px'; box.style.top = '0'; box.style.whiteSpace = 'pre';
  document.body.append(box);
  const width = (text, font) => {
    const s = document.createElement('span');
    s.textContent = text; s.style.font = font; box.append(s);
    const w = s.getBoundingClientRect().width; s.remove(); return w;
  };
  const cv = document.createElement('canvas').getContext('2d');
  const sig = (text, font) => {
    cv.font = font;
    const m = cv.measureText(text);
    return [width(text, font), m.width, m.actualBoundingBoxAscent, m.actualBoundingBoxDescent, m.actualBoundingBoxLeft, m.actualBoundingBoxRight];
  };
  const spread = sigs => Math.max(...sigs[0].map((_, i) => Math.max(...sigs.map(s => s[i])) - Math.min(...sigs.map(s => s[i]))));
  const out = [];
  for (const [fam, w] of faces) {
    const other = fam === 'Inter' ? 'Space Grotesk' : 'Inter';
    const fallbacks = ['monospace', 'serif', `"${other}"`];
    for (const text of probes) {
      await document.fonts.load(`${w} 64px "${fam}"`, text);
      await document.fonts.load(`600 64px "${other}"`, text);
      const chars = [...new Set(text)].map(c => {
        const withFont = fallbacks.map(fb => sig(c, `${w} 64px "${fam}", ${fb}`));
        const control = fallbacks.map(fb => sig(c, `${w} 64px ${fb}`));
        return {c, withFont, control, spreadWith: spread(withFont), spreadControl: spread(control)};
      });
      const whole = fallbacks.map(fb => width(text, `${w} 64px "${fam}", ${fb}`));
      const loaded = [...document.fonts].some(f => f.family.replace(/"/g, '') === fam && f.status === 'loaded');
      out.push({fam, w, text, chars, whole, loaded});
    }
  }
  box.remove();
  return out;
}"""


def fonts(page):
    page.goto(BASE + "/admin/login")
    page.wait_for_load_state("networkidle")
    for r in page.evaluate(MEASURE, [PROBES, FACES]):
        label = f'{r["fam"]} {r["w"]} "{r["text"]}"'
        fallback = [(c["c"], c["withFont"]) for c in r["chars"] if c["spreadWith"] > 0.01]
        blind = [(c["c"], c["control"]) for c in r["chars"] if c["spreadControl"] < 0.5]
        check(f"{label}: no fallback font", r["loaded"] and not fallback and max(r["whole"]) - min(r["whole"]) < 0.01,
              f"loaded={r['loaded']} fallback for {fallback} widths {r['whole']}")
        check(f"{label}: a fallback would show (control)", not blind, f"the three fallbacks draw {blind} alike")
    if BROWSER == "chrome":
        cdp = page.context.new_cdp_session(page)
        cdp.send("DOM.enable")
        cdp.send("CSS.enable")
        for i, (fam, w) in enumerate(FACES):
            for j, text in enumerate(PROBES):
                pid = f"font-probe-{i}-{j}"
                page.evaluate("""async ([id, text, font]) => { const s = document.createElement('span'); s.id = id; s.textContent = text;
                    s.style.font = font; document.body.append(s); await document.fonts.load(font, text);
                    s.getBoundingClientRect(); await new Promise(r => requestAnimationFrame(() => r())); return true; }""",
                              [pid, text, f'{w} 32px "{fam}"'])
                used = []
                for _ in range(10):  # the text node is shaped at the next layout
                    root = cdp.send("DOM.getDocument")["root"]["nodeId"]
                    node = cdp.send("DOM.querySelector", {"nodeId": root, "selector": "#" + pid})["nodeId"]
                    used = cdp.send("CSS.getPlatformFontsForNode", {"nodeId": node})["fonts"]
                    if used:
                        break
                    time.sleep(0.2)
                # one font, ours (glyphs may be fewer than characters: Space Grotesk joins some pairs)
                ok = len(used) == 1 and used[0]["isCustomFont"] and used[0]["familyName"].startswith(fam) and used[0]["glyphCount"] > 0
                check(f'{fam} {w} "{text}": Chromium draws it with the web font alone', ok, used)


SIDEBAR = """() => {
  const sb = document.getElementById('sidebar'), t = document.querySelector('[data-sidebar-toggle]');
  return { width: Math.round(sb.getBoundingClientRect().width), collapsed: document.body.classList.contains('sb-collapsed'),
    expanded: t.getAttribute('aria-expanded'), label: t.getAttribute('aria-label'),
    cookie: document.cookie.split('; ').filter(c => c.startsWith('admin_sb=')).join(''),
    focus: document.activeElement === t };
}"""


def toggle_sidebar(page, status=204):
    with page.expect_response(lambda r: r.url.endswith("/admin/account/prefs") and r.request.method == "POST") as resp:
        page.click("[data-sidebar-toggle]")
    check(f"sidebar preference answered {status}", resp.value.status == status, resp.value.status)
    page.wait_for_timeout(150)  # the cookie is set after the response
    return page.evaluate(SIDEBAR)


def sidebar(br, page, quiet):
    page.goto(BASE + "/admin/videos")
    s = page.evaluate(SIDEBAR)
    check("sidebar: 232 px, expanded", s["width"] == 232 and not s["collapsed"] and s["expanded"] == "true", s)
    s = toggle_sidebar(page)
    check("sidebar: collapsed to 76 px, state and label follow, focus stays", s["width"] == 76 and s["collapsed"] and
          s["expanded"] == "false" and s["label"] and s["focus"], s)
    host = urllib.parse.urlsplit(BASE).hostname  # the previous release's cookie, as it set it
    page.context.add_cookies([{"name": "admin_sb", "value": "0", "domain": host, "path": "/admin", "secure": True, "sameSite": "Strict"}])
    s = toggle_sidebar(page)
    s = toggle_sidebar(page)
    check("sidebar: saved preference removes the old cookie", s["collapsed"] and not s["cookie"], s)
    page.reload()
    s = page.evaluate(SIDEBAR)
    check("sidebar: collapsed after a reload (rendered by the server)", s["collapsed"] and s["width"] == 76, s)
    other = br.new_context(viewport={"width": 1440, "height": 920}, ignore_https_errors=True, locale="uz-UZ")
    p2 = login(other, EDITOR)
    p2.goto(BASE + "/admin/upload")
    s = p2.evaluate(SIDEBAR)
    check("sidebar: collapsed in a second browser context", s["collapsed"] and s["width"] == 76, s)
    other.close()
    # rollback: the previous release answers 400 for the unknown key
    page.route("**/admin/account/prefs", lambda route: route.fulfill(status=400, content_type="application/json", body='{"error":"invalid"}'))
    quiet.append("/admin/account/prefs")  # the browser's own network log line for the 400 is expected
    errs = []

    def on_error(e):
        errs.append(str(e))
    shown = """() => [...document.querySelectorAll('.flash, [role="alert"], [role="status"]')]
      .filter(e => e.getClientRects().length && e.textContent.trim()).map(e => e.textContent.trim())"""
    before = page.evaluate(shown)
    page.on("pageerror", on_error)
    s = toggle_sidebar(page, 400)
    page.remove_listener("pageerror", on_error)
    after = page.evaluate(shown)
    alerts = [m for m in after if m not in before]
    check("sidebar: a 400 is ignored silently (no error, no message, the sidebar switched)",
          not errs and not alerts and not s["collapsed"] and s["expanded"] == "true", {"errors": errs[:2], "alerts": alerts, "state": s})
    check("sidebar: on a 400 the old cookie keeps the state", s["cookie"] == "admin_sb=0", s)
    page.unroute("**/admin/account/prefs")
    quiet.remove("/admin/account/prefs")
    s = toggle_sidebar(page)
    page.reload()
    s = page.evaluate(SIDEBAR)
    check("sidebar: saved again once the server knows the key", s["collapsed"] and not s["cookie"], s)
    s = toggle_sidebar(page)
    check("sidebar: expanded again", not s["collapsed"] and s["width"] == 232, s)


def phone(br):
    ctx = br.new_context(viewport={"width": 390, "height": 844}, ignore_https_errors=True, locale="uz-UZ", has_touch=True)
    page = login(ctx, EDITOR)
    page.goto(BASE + "/admin/videos")
    bar = page.locator(".topbar")
    check("phone: the bar with the menu button", bar.is_visible() and page.locator(".hamburger").is_visible() and not page.locator(".sb-toggle").is_visible())
    page.click(".hamburger")
    page.wait_for_function("document.body.classList.contains('drawer-open')")
    page.wait_for_timeout(300)
    labels = page.locator("#sidebar .sb-link .sb-label").evaluate_all("els => els.filter(e => e.getBoundingClientRect().width > 20).length")
    focused = page.evaluate("document.activeElement.closest('#sidebar') !== null")
    check("phone: the drawer shows the full sidebar and takes the focus", labels >= 3 and focused, {"labels": labels, "focus": focused})
    page.keyboard.press("Escape")
    page.wait_for_function("!document.body.classList.contains('drawer-open')")
    check("phone: Escape closes the drawer", True)
    ctx.close()


def totp(secret, t=None):
    key = base64.b32decode(secret + "=" * (-len(secret) % 8))
    step = int((t or time.time()) // 30)
    h = hmac.new(key, struct.pack(">Q", step), hashlib.sha1).digest()
    o = h[-1] & 0x0F
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000), step


AUTH = """() => { const c = document.querySelector('.auth-card'), s = c && getComputedStyle(c);
  return { auth: document.documentElement.classList.contains('auth'), theme: document.documentElement.dataset.theme,
    page: getComputedStyle(document.documentElement).backgroundColor, card: s && s.backgroundColor,
    blur: s && (s.backdropFilter || s.webkitBackdropFilter || 'none'), nav: !!document.getElementById('sidebar') }; }"""

OTP = """() => { const f = document.getElementById('totp-code'), boxes = [...document.querySelectorAll('.otp-boxes span')];
  const cur = boxes.findIndex(b => b.classList.contains('cur'));
  return { value: f.value, boxes: boxes.map(b => b.textContent).join(''), cur, focused: document.activeElement === f,
    shown: boxes.length === 6 && boxes[0].getBoundingClientRect().width > 30, field: getComputedStyle(f).opacity,
    ring: cur >= 0 ? getComputedStyle(boxes[cur]).outlineStyle : '' }; }"""

def otp_state(page):
    """The 2FA code's state once the page has applied autofocus (at the next rendering update,
    which can come after "load"); if the focus never arrives, the state shows where it is."""
    try:
        wait_js(page, "document.activeElement && document.activeElement.id === 'totp-code'", 5)
    except TimeoutError:
        pass
    return page.evaluate(OTP)


def paste(page, text):
    """A real paste: copy the text from a scratch field with the keyboard, paste it into the code."""
    page.evaluate("""(t) => { const a = document.createElement('textarea'); a.id = 'clip'; a.value = t;
      document.body.append(a); a.focus(); a.select(); }""", text)
    page.keyboard.press("ControlOrMeta+c")
    page.evaluate("document.getElementById('clip').remove()")
    page.focus("#totp-code")
    page.keyboard.press("ControlOrMeta+v")


def password_step(page, email):
    page.goto(BASE + "/admin/login")
    page.fill("input[name=email]", email)
    page.fill("input[name=password]", PASSWORD)
    page.click("form[action='/admin/login'] button[type=submit]")
    page.wait_for_url("**/admin/login/totp**")


# The sign-in step makes ~8 attempts; its own client IP (the stack trusts X-Real-IP, like nginx
# sets it) keeps them out of the per-IP login limit that the other steps and browsers share.
SIGNIN_IP = {"X-Real-IP": {"chrome": "198.51.100.11", "firefox": "198.51.100.12", "webkit": "198.51.100.13"}[BROWSER]}


def signin(br, watch, quiet):
    ctx = br.new_context(viewport={"width": 1440, "height": 920}, ignore_https_errors=True, locale="uz-UZ", color_scheme="light",
                         extra_http_headers=SIGNIN_IP)
    page = watch(login(ctx, VIEWER))  # the viewer turns 2FA on (the other steps sign in as the editor)
    page.goto(BASE + "/admin/account")
    page.click("form[action='/admin/account/2fa/start'] button")
    secret = re.sub(r"\s+", "", page.text_content("#totp-key"))
    page.fill("form[action='/admin/account/2fa/confirm'] input[name=code]", totp(secret)[0])
    page.click("form[action='/admin/account/2fa/confirm'] button")
    page.wait_for_selector(".flash")
    check("2FA turned on for the viewer", page.locator(".flash-ok").count() == 1, page.text_content(".flash"))
    used = totp(secret)[1]
    page.click("form[data-logout] button")
    page.wait_for_url("**/admin/login?msg=ok.logged_out")
    a = page.evaluate(AUTH)
    check("sign-in: dark in a light browser, no navigation", a["auth"] and a["theme"] == "dark" and a["page"] == "rgb(7, 11, 26)" and not a["nav"], a)
    check("sign-in: the card is blurred glass", "blur(24px)" in a["blur"] and a["card"] == "rgba(255, 255, 255, 0.08)", a)
    check("sign-in: the signed-out message shows", page.locator(".flash-ok").is_visible())
    if BROWSER == "chrome":  # Firefox and WebKit do not know prefers-reduced-transparency yet
        cdp = ctx.new_cdp_session(page)
        cdp.send("Emulation.setEmulatedMedia", {"features": [{"name": "prefers-reduced-transparency", "value": "reduce"}]})
        a = page.evaluate(AUTH)
        check("sign-in: reduced transparency gives a solid card", a["blur"] == "none" and a["card"] == "rgb(21, 27, 48)", a)
        cdp.send("Emulation.setEmulatedMedia", {"features": []})

    password_step(page, VIEWER)
    o = otp_state(page)
    check("2FA: six boxes over an invisible, focused field", o["shown"] and o["field"] == "0" and o["focused"] and o["cur"] == 0, o)
    check("2FA: the current box carries the focus ring", o["ring"] == "solid", o)
    page.keyboard.type("12")
    o = page.evaluate(OTP)
    check("2FA: typed digits fill the boxes", o["value"] == "12" and o["boxes"] == "12" and o["cur"] == 2, o)
    page.keyboard.press("Backspace")
    o = page.evaluate(OTP)
    check("2FA: Backspace empties the last box", o["value"] == "1" and o["boxes"] == "1" and o["cur"] == 1, o)
    paste(page, "123 456")
    o = page.evaluate(OTP)
    check('2FA: pasting "123 456" fills all six', o["value"] == "123456" and o["boxes"] == "123456" and o["cur"] == 5, o)
    page.keyboard.type("7")
    o = page.evaluate(OTP)
    check("2FA: no seventh digit", o["value"] == "123456", o)
    page.click("#totp-code", position={"x": 12, "y": 27})  # on the first box: the caret still goes to the end
    page.keyboard.press("Backspace")
    page.keyboard.press("Backspace")
    page.keyboard.type("a9b")
    o = page.evaluate(OTP)
    check("2FA: a click keeps the caret at the end; letters are dropped", o["value"] == "12349" and o["boxes"] == "12349", o)
    page.keyboard.press("Backspace")
    code = totp(secret)[0]
    page.keyboard.type("%06d" % ((int(code) + 1) % 1000000))
    quiet.append("/admin/login/totp")  # the browser logs the 401 itself
    with page.expect_navigation():
        page.keyboard.press("Enter")
    o = otp_state(page)
    check("2FA: a wrong code is refused, the boxes start again", "/admin/login/totp" in page.url and page.locator("[role=alert]").is_visible() and
          o["value"] == "" and o["boxes"] == "" and o["focused"], o)
    page.click(".auth-back button")
    page.wait_for_url(lambda u: u.rstrip("/").endswith("/admin/login"))
    page.goto(BASE + "/admin/login/totp")
    check('2FA: "Back" ends the password-only session', page.url.rstrip("/").endswith("/admin/login"), page.url)
    quiet.remove("/admin/login/totp")

    password_step(page, VIEWER)
    while totp(secret)[1] <= used:  # each code works once
        time.sleep(1)
    code, used = totp(secret)
    otp_state(page)  # the code field has the focus
    page.keyboard.type(code)
    page.keyboard.press("Enter")
    page.wait_for_url(lambda u: "/admin/login" not in u)
    check("2FA: the right code, typed, signs in", page.url.rstrip("/").endswith("/admin"), page.url)
    ctx.close()

    nojs = br.new_context(viewport={"width": 390, "height": 844}, ignore_https_errors=True, locale="uz-UZ", java_script_enabled=False,
                          extra_http_headers=SIGNIN_IP)
    page = watch(nojs.new_page())
    password_step(page, VIEWER)
    field, boxes = page.locator("#totp-code"), page.locator(".otp-boxes")
    box = field.bounding_box()
    check("2FA without JS: the plain field, no boxes", field.is_visible() and not boxes.is_visible() and box and box["height"] >= 40, box)
    while totp(secret)[1] <= used:
        time.sleep(1)
    field.fill(totp(secret)[0])
    page.click("form[action='/admin/login/totp'] button[type=submit]")
    page.wait_for_url(lambda u: "/admin/login" not in u)
    check("2FA without JS: signs in", page.url.rstrip("/").endswith("/admin"), page.url)
    nojs.close()


FOCUSED = r"""() => {
  const el = document.activeElement;
  if (!el || el === document.body) return null;
  const parse = s => { const m = s && s.match(/rgba?\(([^)]+)\)/); if (!m) return null;
    const p = m[1].split(/[ ,\/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; };
  const over = (t, b) => { const a = t[3] + b[3] * (1 - t[3]); return a ? [0, 1, 2].map(i => (t[i] * t[3] + b[i] * b[3] * (1 - t[3])) / a).concat([a]) : [0, 0, 0, 0]; };
  const lum = c => { const f = v => { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const ratio = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
  const bgAround = e => { // what the ring is drawn on: the parent's backgrounds composited down to an opaque one
    const layers = [];
    for (let p = e.parentElement; p; p = p.parentElement) {
      const c = parse(getComputedStyle(p).backgroundColor);
      if (c && c[3] > 0) { layers.push(c); if (c[3] >= 1) break; }
    }
    let acc = [255, 255, 255, 1];
    for (let i = layers.length - 1; i >= 0; i--) acc = over(layers[i], acc);
    return acc;
  };
  // the ring: an outline of 2 px or more, or a box-shadow ring; a visually hidden control shows
  // it on its visible part (a status chip's label, the 2FA code's current box)
  const ringOf = e => {
    const cs = getComputedStyle(e);
    if (cs.outlineStyle !== 'none' && parseFloat(cs.outlineWidth) >= 2) return parse(cs.outlineColor);
    if (cs.boxShadow && cs.boxShadow !== 'none') { const cols = cs.boxShadow.match(/rgba?\([^)]*\)/g) || []; return parse(cols[cols.length - 1]); }
    return null;
  };
  let shown = el;
  if (el.matches('.fchip input')) shown = el.nextElementSibling;
  if (el.matches('#totp-code')) shown = document.querySelector('.otp-boxes .cur') || el;
  const ring = ringOf(shown);
  const r = shown.getBoundingClientRect();
  return { what: (el.tagName + '.' + (el.className || '').toString().split(' ')[0] + ' ' + (el.getAttribute('aria-label') || el.textContent || '').trim().slice(0, 24)).trim(),
    visible: r.width > 0 && r.height > 0 && r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth,
    ring: !!ring, contrast: ring ? Math.round(ratio(over(ring, bgAround(shown)), bgAround(shown)) * 100) / 100 : 0 };
}"""


def focus(page):
    """Keyboard focus: Tab from the top of a page reaches the skip link first, and every focused
    control is on screen with a ring of 2 px or more at 3:1 against what is around it."""
    tab = "Alt+Tab" if BROWSER == "webkit" else "Tab"  # WebKit's Tab skips links unless Option is held
    for path, scheme in (("/admin/", "light"), ("/admin/videos", "dark"), ("/admin/upload", "light"), ("/admin/account", "dark")):
        page.emulate_media(color_scheme=scheme)
        page.goto(BASE + path)
        page.wait_for_load_state("load")
        page.evaluate("document.activeElement && document.activeElement.blur()")
        seen, bad = [], []
        for i in range(30):
            page.keyboard.press(tab)
            f = page.evaluate(FOCUSED)
            if f is None:
                continue
            seen.append(f["what"])
            if not (f["visible"] and f["ring"] and f["contrast"] >= 3):
                bad.append(f)
        first = seen[0] if seen else ""
        check(f"focus {path} ({scheme}): Tab starts at the skip link", first.startswith("A.skip"), first)
        check(f"focus {path} ({scheme}): {len(seen)} stops, each on screen with a 3:1 ring", len(seen) >= 10 and not bad, bad[:4])
    page.emulate_media(color_scheme="light")


MOTION = r"""() => {
  const moving = [];
  for (const el of document.querySelectorAll('*')) for (const pseudo of [null, '::before', '::after']) {
    const cs = getComputedStyle(el, pseudo);
    const t = cs.transitionDuration.split(',').some(d => parseFloat(d) > 0);
    const a = cs.animationName !== 'none' && cs.animationDuration.split(',').some(d => parseFloat(d) > 0);
    if (t || a) moving.push((el.className || el.tagName).toString().slice(0, 30) + (pseudo || '') + (a ? ' animation' : ' transition'));
  }
  return moving;
}"""


def reduced_motion(page):
    """prefers-reduced-motion: no transition or animation anywhere (a card does not lift on hover);
    without it the panel does move (the check would notice)."""
    page.emulate_media(reduced_motion="no-preference")
    page.goto(BASE + "/admin/")
    page.wait_for_load_state("load")
    moving = page.evaluate(MOTION)
    page.emulate_media(reduced_motion="reduce")
    still = page.evaluate(MOTION)
    page.hover("a.stat")
    page.wait_for_timeout(300)
    lift = page.eval_on_selector("a.stat", "e => getComputedStyle(e).transform")
    check("reduced motion: nothing moves, a stat card does not lift", not still and lift in ("none", "matrix(1, 0, 0, 1, 0, 0)"), {"moving": still[:5], "transform": lift})
    check("reduced motion: without the preference the panel moves (control)", len(moving) >= 5, len(moving))
    page.goto(BASE + "/admin/videos")
    page.wait_for_load_state("load")
    still = page.evaluate(MOTION)
    check("reduced motion: nothing moves on Videos either", not still, still[:5])
    page.emulate_media(reduced_motion="no-preference")


COPY_STATE = """() => {
  const b = document.querySelector('.secret-box [data-copy="#new-key"]'), cs = getComputedStyle(b);
  const rgb = v => v.match(/[\\d.]+/g).slice(0, 3).map(Number);
  const lum = c => { const f = v => { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const x = lum(rgb(cs.color)), y = lum(rgb(cs.backgroundColor));
  return { label: b.textContent.trim(), cls: b.className, color: cs.color, bg: cs.backgroundColor, status: document.getElementById('copy-status').textContent,
           selected: String(getSelection()).trim(), copied: window.__copied || [], ratio: Math.round((Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05) * 100) / 100 };
}"""


# Its own client address: the three browsers share one stack, and without it this sign-in would be
# the twelfth from the proxy's address, over the budget of ten (server.go loginLimit).
COPY_IP = {"X-Real-IP": {"chrome": "198.51.100.41", "firefox": "198.51.100.42", "webkit": "198.51.100.43"}[BROWSER]}


def secret_copy(br, watch):
    """A new API key (shown once): the copy button shows and announces what happened, both ways."""
    ctx = br.new_context(viewport={"width": 1440, "height": 920}, ignore_https_errors=True, locale="uz-UZ",
                         extra_http_headers=COPY_IP)
    page = watch(login(ctx, f"admin-{BROWSER}@example.com"))
    page.goto(BASE + "/admin/apikeys")
    page.fill("#new-key-form input[name=name]", f"nusxa-{BROWSER}")
    page.click("#new-key-form button[type=submit]")
    page.wait_for_selector(".secret-box #new-key")
    key = page.text_content("#new-key").strip()
    rest = page.evaluate(COPY_STATE)
    # the page's own clipboard calls, answered here: the browsers' clipboard permissions differ
    page.evaluate("""() => { window.__copied = [];
        navigator.clipboard.writeText = t => { window.__copied.push(t); return Promise.resolve(); }; }""")
    page.click('.secret-box [data-copy="#new-key"]')
    wait_js(page, "document.getElementById('copy-status').textContent !== ''", timeout=5)
    for scheme in ("light", "dark"):
        page.emulate_media(color_scheme=scheme)
        time.sleep(0.35)  # the theme's transitions end
        got = page.evaluate(COPY_STATE)
        copied = got.pop("copied") == [key]  # the key itself stays out of the log
        check(f"copy: the key is copied, the button says so and changes ({scheme})",
              copied and got["label"] == got["status"] == "Nusxalandi" and "copied" in got["cls"]
              and got["bg"] != rest["bg"] and got["ratio"] >= 4.5, {"rest": rest["bg"], "copied": copied, **got})
    page.emulate_media(color_scheme="light")
    time.sleep(0.35)
    page.evaluate("() => { navigator.clipboard.writeText = () => Promise.reject(new DOMException('denied', 'NotAllowedError')); }")
    page.click('.secret-box [data-copy="#new-key"]')
    wait_js(page, "/belgilandi/.test(document.getElementById('copy-status').textContent)", timeout=5)
    time.sleep(0.35)  # the button's colours change with a transition (--dur)
    got = page.evaluate(COPY_STATE)
    got.pop("copied")
    selected = got.pop("selected") == key
    check("copy refused: the button says so, the key is selected for Ctrl+C",
          got["label"] == "Nusxalab boʻlmadi" and "copy-failed" in got["cls"] and selected and got["color"] == "rgb(153, 27, 27)"
          and got["ratio"] >= 4.5, {"selected": selected, **got})
    ctx.close()


def main():
    errors, foreign = [], []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1440, "height": 920}, ignore_https_errors=True, locale="uz-UZ")

        def on_request(req):
            if not req.url.startswith(BASE + "/") and not req.url.startswith(("data:", "blob:", "about:")):
                foreign.append(req.url)
        ctx.on("request", on_request)
        page = ctx.new_page()
        cur = {"step": ""}
        quiet = []  # URLs whose failed responses are expected (the browser logs them itself)

        def on_console(m):
            if m.type == "error" and not any(q in m.text or q in (m.location or {}).get("url", "") for q in quiet):
                errors.append(cur["step"] + ": " + m.text)
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
        state = {}

        def signed_in():
            state["page"] = login(ctx, EDITOR)
            state["page"].on("console", on_console)
            state["page"].on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
            state["page"].goto(BASE + "/admin/videos")
        def watch(pg):
            pg.on("console", on_console)
            pg.on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
            return pg
        steps = [("fonts", lambda: fonts(page)), ("signed in", signed_in), ("sidebar", lambda: sidebar(br, state["page"], quiet)),
                 ("phone", lambda: phone(br)), ("focus", lambda: focus(state["page"])),
                 ("reduced motion", lambda: reduced_motion(state["page"])), ("copy", lambda: secret_copy(br, watch)),
                 ("sign-in", lambda: signin(br, watch, quiet))]
        for name, fn in steps:
            cur["step"] = name
            try:
                fn()
            except Exception as e:  # report and continue with the next part
                check(f"{name}: no exception", False, repr(e)[:400])
        check("no console errors", not errors, errors[:5])
        check("no request leaves the panel's origin", not foreign, foreign[:5])
        br.close()
    results["ok"] = all(c["ok"] for c in results["checks"].values())
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
