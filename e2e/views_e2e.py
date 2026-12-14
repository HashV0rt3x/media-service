"""Views e2e (Phase 17), one browser per run, against the isolated stack with the Finder seed:

  SEED_SQL=e2e/finder_seed.sql e2e/run_admin_stack.sh e2e/views_e2e.py

Shortcuts: 1–4 switch list / grid / columns / gallery while the list has focus (focus stays on
the same item), never while typing in a field or with a modifier; the toolbar tooltips name them.
Columns, mouse: a folder opens in the next column, a video in a preview, the path stays marked,
the path comes back after a reload, right-click menu, drag a video onto a folder of another column,
files dropped on a column go into that folder. Columns, keyboard: Right into a folder, Down,
Left back, Space quick look, Enter opens. Density: compact rows, remembered. Viewer: nothing to
drag in the columns. 5,000 items: the "Katta" folder in the grid (pointer resting over the cards)
and in a column loads every page and scrolls; frame times are recorded.
"""

import json
import os
import sys
import time

from playwright.sync_api import sync_playwright

from finder_e2e import (BASE, BROWSER, EDITOR, MOD, SHOT_CSP, VIEWER, check, frame_stats, goto_videos, login, results, row,
                        selected, shot, shots_taken, status, wait_js, wait_rows)

results["browser"] = BROWSER


# Contrast of the state of the selected column item: its colour over its own background, composited
# through the translucent layers down to the first opaque one.
STATE_CONTRAST = """() => {
  const s = document.querySelector('.fcols .fci[aria-selected="true"] .fci-state');
  if (!s) return null;
  const parse = v => {
    let m = v.match(/rgba?\\(([^)]+)\\)/);
    if (m) { const p = m[1].split(/[ ,\\/]+/).filter(Boolean).map(Number); return [p[0], p[1], p[2], p.length > 3 ? p[3] : 1]; }
    m = v.match(/color\\(srgb ([^)]+)\\)/);
    if (m) { const p = m[1].split(/[ \\/]+/).filter(Boolean).map(Number); return [p[0] * 255, p[1] * 255, p[2] * 255, p.length > 3 ? p[3] : 1]; }
    return null;
  };
  const over = (t, b) => { const a = t[3] + b[3] * (1 - t[3]); return [0, 1, 2].map(i => (t[i] * t[3] + b[i] * b[3] * (1 - t[3])) / a).concat([a]); };
  const lum = c => { const f = v => { v /= 255; return v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
  const layers = [];
  for (let e = s; e; e = e.parentElement) {
    const bg = parse(getComputedStyle(e).backgroundColor);
    if (bg && bg[3] > 0) layers.push(bg);
    if (bg && bg[3] >= 1) break;
  }
  let bg = [255, 255, 255, 1];
  for (let i = layers.length - 1; i >= 0; i--) bg = over(layers[i], bg);
  const fg = over(parse(getComputedStyle(s).color), bg), x = lum(fg), y = lum(bg);
  return { text: s.textContent.trim(), color: getComputedStyle(s).color, background: bg.map(Math.round).join(','),
           row: getComputedStyle(s.closest('.fci')).backgroundColor,
           ratio: Math.round((Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05) * 100) / 100 };
}"""


def set_view(page, view, density="comfortable"):
    st = page.evaluate("""([v, d]) => fetch('/admin/account/prefs', {method: 'POST', headers: {'Content-Type': 'application/json',
        'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content}, body: JSON.stringify({view: v, density: d})}).then(r => r.status)""",
                       [view, density])
    assert st in (200, 204), st


def view_now(page):
    return page.evaluate("document.getElementById('finder') ? document.getElementById('finder').dataset.mode : ''")


def active_name(page):
    return page.evaluate("document.activeElement && document.activeElement.dataset ? (document.activeElement.dataset.name || '') : ''")


def cols(page):
    """Labels of the columns, left to right, and whether a preview is shown."""
    return page.evaluate("""() => ({cols: Array.from(document.querySelectorAll('.fcols .fcol')).map(c => c.getAttribute('aria-label')),
        busy: document.querySelectorAll('.fcols [aria-busy]').length, preview: (document.querySelector('.fcols .fcol-pv .gal-title') || {}).textContent || ''})""")


def col_item(page, col_label, name):
    return page.locator(f'.fcols .fcol[aria-label="{col_label}"] .fr[data-name="{name}"]')


def wait_cols(page, n, timeout=15):
    return wait_js(page, f"document.querySelectorAll('.fcols .fcol').length === {n} && !document.querySelector('.fcols [aria-busy]')", timeout)


def shortcuts(page):
    set_view(page, "list")
    goto_videos(page)
    titles = page.eval_on_selector_all(".finder-bar [data-view]", "bs => bs.map(b => b.dataset.view + ':' + b.title)")
    want = {"list": 1, "grid": 2, "columns": 3, "gallery": 4}
    check("toolbar tooltips name 1–4", len(titles) == 4 and all(t.endswith(f"({want[t.split(':')[0]]})") for t in titles), titles)
    row(page, "Kirish").locator(".fr-thumb").click()
    for key, mode in (("2", "grid"), ("3", "columns"), ("4", "gallery"), ("1", "list")):
        page.keyboard.press(key)
        try:
            wait_js(page, f"document.getElementById('finder') && document.getElementById('finder').dataset.mode === '{mode}' && document.activeElement && document.activeElement.matches('#finder .fr')")
        except TimeoutError:
            pass
        check(f"key {key} → {mode}, focus kept", view_now(page) == mode and active_name(page) == "Kirish", f"{view_now(page)} {active_name(page)}")
    page.focus("input[name=q]")
    page.keyboard.type("2")
    time.sleep(0.6)
    check("a digit typed into the search field does not switch", view_now(page) == "list", view_now(page))
    page.fill("input[name=q]", "")
    time.sleep(0.6)
    wait_rows(page)
    row(page, "Kirish").locator(".fr-thumb").click()
    page.keyboard.press(f"{MOD}+2")
    page.keyboard.press("Alt+3")
    time.sleep(0.6)
    check("a digit with a modifier does not switch", view_now(page) == "list", view_now(page))


def columns_mouse(page):
    set_view(page, "columns")
    page.evaluate("sessionStorage.clear()")
    goto_videos(page)
    check("columns view", page.locator(".fcols .fcol#finder").count() == 1, cols(page))
    col_item(page, page.locator(".fcols .fcol").first.get_attribute("aria-label"), "Kurs").click()
    wait_cols(page, 2)
    c = cols(page)
    check("a folder opens in the next column", c["cols"][1:] == ["Kurs"] and col_item(page, "Kurs", "Hafta 1").count() == 1, c)
    col_item(page, "Kurs", "Hafta 1").click()
    wait_cols(page, 3)
    col_item(page, "Hafta 1", "Hafta video 1").click()
    wait_js(page, "document.querySelector('.fcols .fcol-pv .gal-title')")
    c = cols(page)
    check("a video opens in the preview", c["cols"][1:] == ["Kurs", "Hafta 1"] and c["preview"] == "Hafta video 1", c)
    path = page.eval_on_selector_all('.fcols .fcol .fr[aria-selected="true"]', "els => els.map(e => e.dataset.name)")
    check("the path stays marked", path == ["Kurs", "Hafta 1", "Hafta video 1"], path)
    for scheme in ("dark", "light"):  # the selected video's state ("Yuklandi") on the solid selection
        page.emulate_media(color_scheme=scheme)
        time.sleep(0.35)  # the theme's transitions end
        r = page.evaluate(STATE_CONTRAST)
        check(f"a selected item's state is AA ({scheme})", r is not None and r["ratio"] >= 4.5, r)
    col_item(page, "Kurs", "Hafta 2").click()
    wait_cols(page, 3)
    c = cols(page)
    check("an empty folder: an empty column", c["cols"][1:] == ["Kurs", "Hafta 2"] and page.locator(".fcols .fcol-empty").count() == 1 and not c["preview"], c)
    page.reload()
    wait_rows(page)
    try:
        wait_cols(page, 3)
    except TimeoutError:
        pass
    c = cols(page)
    check("the path comes back after a reload", c["cols"][1:] == ["Kurs", "Hafta 2"], c)
    col_item(page, "Kurs", "Hafta 1").click(button="right")
    page.wait_for_selector("#finder-menu:not([hidden])")
    items = page.eval_on_selector_all("#finder-menu [role=menuitem]:not([hidden])", "els => els.map(e => e.dataset.act)")
    check("context menu in a column", "rename" in items and "move" in items and "delete" in items, items)
    page.keyboard.press("Escape")
    # a top-level video dragged onto a folder of the second column (the columns stay open while dragging)
    wait_cols(page, 3)
    col_item(page, page.locator(".fcols .fcol").first.get_attribute("aria-label"), "Xulosa").drag_to(col_item(page, "Kurs", "Hafta 2"))
    try:
        wait_js(page, "/koʻchirildi|moved/.test(document.getElementById('finder-status').textContent)", timeout=10)
        wait_rows(page)
        wait_cols(page, 3)
    except TimeoutError:
        pass
    moved = status(page)
    col_item(page, "Kurs", "Hafta 2").click()
    try:
        wait_js(page, "document.querySelector('.fcols .fcol[aria-label=\"Hafta 2\"] .fr[data-name=\"Xulosa\"]')", timeout=10)
    except TimeoutError:
        pass
    check("drag onto a folder of another column moves", col_item(page, "Hafta 2", "Xulosa").count() == 1, f"{moved} {cols(page)}")
    # files from the OS dropped on the background of a column go into that column's folder
    page.evaluate("""() => {
        const c = document.querySelector('.fcols .fcol[aria-label="Kurs"]');
        const dt = new DataTransfer();
        dt.items.add(new File([new Uint8Array(4096)], "ustun.mp4", { type: "video/mp4" }));
        for (const type of ["dragenter", "dragover", "drop"]) c.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: dt }));
    }""")
    ok = None
    try:
        ok = wait_js(page, "/Kurs/.test(document.getElementById('finder-status').textContent)", timeout=10)
    except TimeoutError:
        pass
    check("files dropped on a column go into its folder", ok is not None, status(page))
    try:  # let that upload settle (WebKit reports a request cut off by navigating as an error)
        wait_js(page, "(s => s.total > 0 && !s.active && !s.waiting)(JSON.parse(document.getElementById('upload-widget').dataset.state || '{}'))", timeout=60)
    except TimeoutError:
        pass
    shot(page, "columns-desktop")
    # back to the top level: the first column itself is no drop target, the path above the heading is
    first = page.locator(".fcols .fcol").first.get_attribute("aria-label")
    if col_item(page, "Hafta 2", "Xulosa").count() == 0:
        col_item(page, "Kurs", "Hafta 2").click()
        wait_cols(page, 3)
    col_item(page, "Hafta 2", "Xulosa").drag_to(page.locator('.crumbs a[data-drop-folder=""]'))
    try:
        wait_js(page, f"document.querySelector('.fcols .fcol[aria-label=\"{first}\"] .fr[data-name=\"Xulosa\"]')", timeout=10)
    except TimeoutError:
        pass
    check("drag onto the top level in the path (columns)", col_item(page, first, "Xulosa").count() == 1, f"{status(page)} {cols(page)}")


def columns_keyboard(page):
    set_view(page, "columns")
    page.evaluate("sessionStorage.clear()")
    goto_videos(page)
    first = page.locator(".fcols .fcol").first.get_attribute("aria-label")
    col_item(page, first, "Kurs").click()
    wait_cols(page, 2)
    page.keyboard.press("ArrowRight")
    try:
        wait_js(page, "document.activeElement.closest('.fcol') && document.activeElement.closest('.fcol').getAttribute('aria-label') === 'Kurs'")
    except TimeoutError:
        pass
    check("Right goes into the folder", active_name(page) == "Hafta 1", active_name(page))
    try:
        wait_cols(page, 3)
    except TimeoutError:
        pass
    check("…and its first item opens", cols(page)["cols"][1:] == ["Kurs", "Hafta 1"], cols(page))
    page.keyboard.press("ArrowDown")
    check("Down", active_name(page) == "Hafta 2", active_name(page))
    page.keyboard.press("ArrowLeft")
    time.sleep(0.3)
    c = cols(page)
    check("Left goes back to the parent, its column stays", active_name(page) == "Kurs" and c["cols"][1:] == ["Kurs"]
          and page.locator('.fcol[aria-label="Kurs"] .fr[aria-selected="true"]').count() == 0, f"{active_name(page)} {c}")
    page.keyboard.press("ArrowRight")
    wait_cols(page, 3)
    page.keyboard.press("ArrowRight")  # into Hafta 1: Lab, then the videos
    time.sleep(0.4)
    page.keyboard.press("End")
    try:
        wait_js(page, "document.querySelector('.fcols .fcol-pv .gal-title')")
    except TimeoutError:
        pass
    check("End selects the last video, its preview shows", cols(page)["preview"] == active_name(page) != "", cols(page))
    page.keyboard.press(" ")
    page.wait_for_selector("#finder-ql[open]")
    check("Space: quick look", page.locator("#finder-ql[open]").count() == 1)
    page.keyboard.press("Escape")
    time.sleep(0.3)
    check("Escape returns focus", page.locator("#finder-ql[open]").count() == 0 and active_name(page) != "", active_name(page))
    page.keyboard.press("Home")
    page.keyboard.press("Enter")
    try:
        page.wait_for_url(lambda u: "folder=" in u, timeout=10000)
    except Exception:  # noqa: BLE001
        pass
    check("Enter opens the folder", "folder=" in page.url, page.url)


def density(page):
    set_view(page, "list")
    goto_videos(page)
    b = page.locator(".finder-bar [data-density]")
    h0 = page.eval_on_selector('#finder .fr[data-name="Kirish"]', "e => e.getBoundingClientRect().height")
    b.click()
    h1 = page.eval_on_selector('#finder .fr[data-name="Kirish"]', "e => e.getBoundingClientRect().height")
    check("compact rows are lower", h1 < h0 and b.get_attribute("aria-pressed") == "true", f"{h0} → {h1}")
    time.sleep(0.5)
    page.reload()
    wait_rows(page)
    check("density remembered", page.locator('#finder[data-density="compact"]').count() == 1)
    page.locator(".finder-bar [data-density]").click()
    time.sleep(0.5)


SCROLL_EL = """([sel, step, frames]) => new Promise(resolve => {
  const el = sel ? document.querySelector(sel) : null;
  const times = []; let last = 0; const t0 = performance.now();
  function f(now) {
    if (last) times.push(now - last);
    last = now;
    if (el) el.scrollBy(0, step); else window.scrollBy(0, step);
    const box = el || document.documentElement;
    const end = box.scrollTop + box.clientHeight >= box.scrollHeight - 2;
    const loading = (el || document).querySelector('.fr-more-row');
    if ((frames && times.length >= frames) || (!frames && end && !loading) || now - t0 > 150000) {
      resolve({ times: [0].concat(times), rows: (el || document).querySelectorAll('.fr').length }); return;
    }
    requestAnimationFrame(f);
  }
  requestAnimationFrame(() => requestAnimationFrame(f));
})"""


def five_thousand(page):
    # no upload widget over the page here (scroll_perf.py measures that case)
    page.evaluate("Object.keys(localStorage).filter(k => k.startsWith('admin-upload-queue')).forEach(k => localStorage.removeItem(k))")
    # grid: the pointer rests over the cards while the page scrolls (the hover case)
    set_view(page, "grid")
    goto_videos(page)
    page.goto(BASE + page.locator('#finder .fr[data-name="Katta"]').get_attribute("data-href"))
    wait_rows(page)
    load = frame_stats(page.evaluate(SCROLL_EL, [None, 900, 0]))
    check("grid: 5,000 cards load while scrolling", load["rows"] == 5000, load)
    page.evaluate("window.scrollTo(0, 0)")
    time.sleep(1)
    box = page.locator("#finder .fr").nth(5).bounding_box()
    page.mouse.move(box["x"] + 40, box["y"] + 40)
    steady = frame_stats(page.evaluate(SCROLL_EL, [None, 120, 600]))
    results["metrics"]["grid_scroll_pointer_over"] = steady
    # Playwright's Linux WebKit paints in software (no GPU): the Phase 16 grid measured 49/60 ms
    # (p50/p95) there on the same machine, the Phase 17 grid 36-45/44-51 ms (ADR 0017)
    limit = 70 if BROWSER == "webkit" else 20
    check(f"grid: scrolling with the pointer over the cards (p95 < {limit} ms)", steady["p95_ms"] < limit, steady)
    # columns: the folder in the second column, scrolled inside the column
    set_view(page, "columns")
    page.evaluate("sessionStorage.clear()")
    goto_videos(page)
    col_item(page, page.locator(".fcols .fcol").first.get_attribute("aria-label"), "Katta").click()
    wait_cols(page, 2)
    load = frame_stats(page.evaluate(SCROLL_EL, ['.fcol[aria-label="Katta"]', 900, 0]))
    ids = page.eval_on_selector_all('.fcol[aria-label="Katta"] .fr', "els => new Set(els.map(e => e.dataset.id)).size")
    check("column: 5,000 items load while scrolling, no duplicates", load["rows"] == 5000 and ids == 5000, f"{load} unique={ids}")
    check("column: loading pages never freezes (every frame < 250 ms)", load["max_ms"] < 250, load)
    page.evaluate("document.querySelector('.fcol[aria-label=\"Katta\"]').scrollTop = 0")
    time.sleep(1)
    box = page.locator('.fcol[aria-label="Katta"] .fr').nth(5).bounding_box()
    page.mouse.move(box["x"] + 40, box["y"] + 10)
    steady = frame_stats(page.evaluate(SCROLL_EL, ['.fcol[aria-label="Katta"]', 120, 600]))
    results["metrics"]["column_scroll_5000"] = steady
    limit = 20
    check(f"column: scrolling 5,000 items (p95 < {limit} ms)", steady["p95_ms"] < limit, steady)


def viewer_checks(br):
    ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
    page = login(ctx, VIEWER)
    set_view(page, "columns")
    page.evaluate("sessionStorage.clear()")
    goto_videos(page)
    col_item(page, page.locator(".fcols .fcol").first.get_attribute("aria-label"), "Kurs").click()
    wait_cols(page, 2)
    check("viewer: nothing to drag in the columns", page.locator('.fcols .fr[draggable="true"]').count() == 0)
    check("viewer: no edit actions", page.locator('#finder-menu [data-act="move"], #finder-menu [data-act="delete"]').count() == 0)
    set_view(page, "list")
    ctx.close()


def main():
    errors = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
        page = login(ctx, EDITOR)
        cur = {"step": ""}
        shot_csp = [0]

        def on_console(m):
            if m.type != "error" or "the server responded with a status of 4" in m.text:
                return
            if BROWSER == "webkit" and m.text.startswith(SHOT_CSP):
                shot_csp[0] += 1
                return
            errors.append(cur["step"] + ": " + m.text)
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
        steps = [("shortcuts", lambda: shortcuts(page)), ("columns-mouse", lambda: columns_mouse(page)),
                 ("columns-keyboard", lambda: columns_keyboard(page)), ("density", lambda: density(page)),
                 ("viewer", lambda: viewer_checks(br)), ("5000", lambda: five_thousand(page))]
        only = [s for s in os.environ.get("E2E_ARGS", "").split(",") if s]
        for name, fn in steps:
            if only and name not in only:
                continue
            cur["step"] = name
            try:
                fn()
            except Exception as e:  # report and continue with the next part
                check(f"{name}: no exception", False, repr(e)[:400])
                shot(page, f"error-{name}")
        try:
            set_view(page, "list")
        except Exception:  # noqa: BLE001
            pass
        check("no console errors", not errors, errors[:5])
        check("no CSP refusals beyond the screenshots' own", shot_csp[0] <= shots_taken[0], f"{shot_csp[0]} refusals, {shots_taken[0]} screenshots")
        br.close()
    results["ok"] = all(c["ok"] for c in results["checks"].values())
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
