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
No request leaves the panel's origin.
"""

import json
import sys
import time

from playwright.sync_api import sync_playwright

from finder_e2e import BASE, BROWSER, EDITOR, check, login, results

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
        page.on("console", lambda m: m.type == "error" and errors.append(cur["step"] + ": " + m.text))
        page.on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
        steps = [("fonts", lambda: fonts(page)), ("signed in", lambda: login(ctx, EDITOR).goto(BASE + "/admin/videos"))]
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
