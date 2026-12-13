"""Scroll frame times of the Videos page for the decisions in ADR 0017 and ADR 0019, one browser
per run, against the isolated stack with the Finder seed:

  SEED_SQL=e2e/finder_seed.sql e2e/run_admin_stack.sh e2e/scroll_perf.py

(E2E_ARGS="grid" measures one view.)

The 5,000-item "Katta" folder is loaded completely (no page loads while measuring), then list and
grid are scrolled from the top for FRAMES frames per pass, in variants switched in place with
CSSOM rules (the CSP allows those) or a class: the page as shipped (the background glows scroll
with the page, the sticky sidebar on its own compositing layer, glass cards, pointer away), the
glows on a fixed layer, the sidebar without its own layer, the sidebar not sticky, the sidebar
collapsed to 76 px (more cards per row), opaque cards and list, the upload widget on screen, and
the pointer resting over the items. Passes of all variants
alternate, ROUNDS times in rotated order, so drift on the machine and the first-pass cost hit all
alike. Prints JSON: per view and variant, p50/p95 and frames over 50 ms of all its frames.
"""

import json
import os
import sys
import time

from playwright.sync_api import sync_playwright

from finder_e2e import BASE, BROWSER, EDITOR, frame_stats, login, row, wait_rows

FRAMES = int(os.environ.get("FRAMES", "300"))
ROUNDS = int(os.environ.get("ROUNDS", "3"))

LOAD_ALL = """() => new Promise(resolve => {
  const t0 = performance.now();
  (function f() {
    window.scrollTo(0, document.documentElement.scrollHeight);
    if (!document.querySelector('#finder .fr-more-row') || performance.now() - t0 > 180000) {
      resolve(document.querySelectorAll('#finder .fr').length); return;
    }
    setTimeout(f, 50);
  })();
})"""

SCROLL = """([step, frames]) => new Promise(resolve => {
  window.scrollTo(0, 0);
  const times = []; let last = 0;
  function f(now) {
    if (last) times.push(now - last);
    last = now;
    window.scrollBy(0, step);
    if (times.length >= frames) { resolve({ times: [0].concat(times), rows: document.querySelectorAll('#finder .fr').length }); return; }
    requestAnimationFrame(f);
  }
  requestAnimationFrame(() => requestAnimationFrame(f));
})"""

VARIANTS = {  # name: (css, upload widget shown, pointer over the items, sidebar collapsed)
    "shipped": ("", False, False, False),
    "bg_fixed": ("body::before { position: fixed !important; }", False, False, False),
    "sb_no_layer": (".sb-inner { will-change: auto !important; }", False, False, False),
    "sb_static": (".sb-inner { position: static !important; height: auto !important; }", False, False, False),
    "sb_collapsed": ("", False, False, True),
    "opaque": (".fcard, .finder { background: var(--panel-solid) !important; }", False, False, False),
    "upw": ("", True, False, False),
    "pointer_over": ("", False, True, False),
}

SET = """([css, upw, collapsed]) => {
  document.body.classList.toggle('sb-collapsed', collapsed);
  const s = document.styleSheets[0];
  for (let i = s.cssRules.length - 1; i >= 0; i--) if (s.cssRules[i].cssText.includes('--perf-probe')) s.deleteRule(i);
  if (css) s.insertRule(css.replace('{', '{ --perf-probe: 1;'), s.cssRules.length);
  const w = document.getElementById('upload-widget');
  if (w) w.hidden = !upw;
  const sb = document.querySelector('.sb-inner'), it = document.querySelector('#finder .fcard, #finder.finder');
  return 'sidebar ' + document.getElementById('sidebar').getBoundingClientRect().width + ' px; glows ' + getComputedStyle(document.body, '::before').position +
    '; sidebar ' + (sb ? getComputedStyle(sb).position + ' ' + getComputedStyle(sb).willChange : '-') +
    '; items ' + (it ? getComputedStyle(it).backgroundColor : '-') + '; widget ' + (w && !w.hidden ? 'shown' : 'hidden');
}"""


def measure(page, view):
    page.click(f'.finder-bar [data-view="{view}"]')
    page.wait_for_selector("ul#finder.fgrid" if view == "grid" else "#finder.finder")
    wait_rows(page)
    out = {"items": page.evaluate(LOAD_ALL)}
    over = page.locator("#finder .fr").nth(3).bounding_box()
    times = {k: [] for k in VARIANTS}
    names = list(VARIANTS)
    for r in range(ROUNDS):
        for name in names[r % len(names):] + names[:r % len(names)]:  # rotated: no variant always goes first
            css, upw, pointer, collapsed = VARIANTS[name]
            out.setdefault(name + "_check", page.evaluate(SET, [css, upw, collapsed]))
            if pointer:
                page.mouse.move(over["x"] + 30, over["y"] + 20)
            else:
                page.mouse.move(5, 5)
            time.sleep(0.4)
            times[name] += page.evaluate(SCROLL, [120, FRAMES])["times"][1:]
    page.evaluate(SET, ["", False, False])
    for name, ts in times.items():
        out[name] = frame_stats({"times": [0] + ts, "rows": out["items"]})
    return out


def main():
    results = {"browser": BROWSER, "frames_per_pass": FRAMES, "rounds": ROUNDS, "views": {}}
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        page = login(ctx, EDITOR)
        page.goto(BASE + "/admin/videos")
        wait_rows(page)
        page.goto(BASE + row(page, "Katta").get_attribute("data-href"))
        wait_rows(page)
        for view in (os.environ.get("E2E_ARGS") or "list grid").split():
            results["views"][view] = v = measure(page, view)
            print(f"# [{BROWSER}] {view}: " + ", ".join(f"{k} {v[k]['p50_ms']}/{v[k]['p95_ms']} ({v[k]['frames_over_50ms']} >50)" for k in VARIANTS),
                  file=sys.stderr, flush=True)
        page.click('.finder-bar [data-view="list"]')
        br.close()
    print(json.dumps(results, indent=2))


if __name__ == "__main__":
    main()
