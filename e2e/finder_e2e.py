"""Finder e2e (Phase 16), one browser per run, against the isolated stack:

  SEED_SQL=e2e/finder_seed.sql e2e/run_admin_stack.sh e2e/finder_e2e.py

Mouse only: expand/collapse (remembered after a reload), click / Ctrl / Shift selection, the
context menu and the "…" menu (move, rename, delete with confirmation), drag-and-drop move onto
a folder and onto the breadcrumb, sort by a header click (remembered), list ↔ grid (remembered),
dropping files from the OS onto a folder queues them in the upload widget.
Keyboard only: Tab into the list, arrows, Right/Left expand/collapse and go to the parent,
Shift+arrows, Space quick look (Escape closes, focus returns), F2 rename, Delete with
confirmation, Enter opens a folder.
Roles: a viewer gets no draggable rows, no move/rename/delete, and the Delete key does nothing.
5,000 items: scrolling the "Katta" folder to the end loads all 25 pages; frame times are measured.
Screenshots: desktop and mobile, light and dark.
"""

import json
import os
import sys
import time

from playwright.sync_api import sync_playwright

from e2e_results import record

BROWSER = os.environ.get("E2E_BROWSER", "chrome")
BASE = os.environ["MEDIA_BASE_URL"].rstrip("/")
PASSWORD = os.environ["ADMIN_PASSWORD"]
SHOTS = os.environ.get("E2E_SHOTS", "")
EDITOR, VIEWER = f"editor-{BROWSER}@example.com", f"viewer-{BROWSER}@example.com"
MOD = "Meta" if sys.platform == "darwin" else "Control"

results = {"browser": BROWSER, "checks": {}, "metrics": {}}
SHOT_CSP = "Refused to apply a stylesheet because its hash"  # WebKit: logged by every Playwright screenshot
shots_taken = [0]


def check(name, ok, detail=""):
    record(results, name, ok, str(detail))
    print(f"# {'ok  ' if ok else 'FAIL'} [{BROWSER}] {name} {detail}", file=sys.stderr, flush=True)
    return ok


def wait_js(page, expr, timeout=30):
    """Polls a JavaScript expression with page.evaluate: wait_for_function needs eval, which the
    panel's CSP (rightly) forbids."""
    end = time.time() + timeout
    while time.time() < end:
        v = page.evaluate("() => " + expr)
        if v:
            return v
        time.sleep(0.1)
    raise TimeoutError("timed out waiting for " + expr)


def shot(page, name):
    if SHOTS:
        # caret="initial": hiding the caret injects a <style>, which the panel's CSP refuses
        page.screenshot(path=os.path.join(SHOTS, f"finder-{BROWSER}-{name}.png"), caret="initial")
        shots_taken[0] += 1


def login(ctx, email):
    page = ctx.new_page()
    page.goto(BASE + "/admin/login")
    page.fill("input[name=email]", email)
    page.fill("input[name=password]", PASSWORD)
    page.click("button[type=submit]")
    page.wait_for_url(lambda u: "/admin/login" not in u)
    return page


def row(page, name):
    return page.locator(f'#finder .fr[data-name="{name}"]')


def names(page, sel="#finder .fr"):
    return page.eval_on_selector_all(sel, "els => els.map(e => e.dataset.name)")


def selected(page):
    return names(page, '#finder .fr[aria-selected="true"]')


def wait_rows(page):
    page.wait_for_selector("#finder")
    page.wait_for_load_state("networkidle")


def status(page):
    return page.text_content("#finder-status") or ""


def goto_videos(page):
    page.goto(BASE + "/admin/videos")
    wait_rows(page)


def open_menu_via_more(page, name):
    r = row(page, name)
    r.hover()
    r.locator("[data-menu]").click()
    page.wait_for_selector("#finder-menu:not([hidden])")


def dialog_ok(page, dlg):
    page.click(f"#{dlg} button[value=ok]")
    wait_js(page, f"!document.getElementById('{dlg}').open")


def mouse_only(page):
    goto_videos(page)
    check("folders first", names(page)[:2] == ["Katta", "Kurs"], names(page)[:5])
    # expand Kurs and Hafta 1 with the triangle
    row(page, "Kurs").locator("[data-twisty]").click()
    page.wait_for_selector('#finder .fr[data-name="Hafta 1"][aria-level="2"]')
    row(page, "Hafta 1").locator("[data-twisty]").click()
    page.wait_for_selector('#finder .fr[data-name="Lab"][aria-level="3"]')
    check("expand loads children", row(page, "Hafta video 1").get_attribute("aria-level") == "3")
    page.wait_for_load_state("networkidle")
    page.reload()
    wait_rows(page)
    check("expanded folders remembered", row(page, "Lab").count() == 1 and row(page, "Kurs").get_attribute("aria-expanded") == "true")
    # collapse Hafta 1
    row(page, "Hafta 1").locator("[data-twisty]").click()
    check("collapse removes children", row(page, "Lab").count() == 0 and row(page, "Hafta video 1").count() == 0)

    # selection
    row(page, "Kirish").locator(".fr-thumb").click()
    row(page, "Xulosa").locator(".fr-thumb").click(modifiers=[MOD])
    check("ctrl/cmd click adds", sorted(selected(page)) == ["Kirish", "Xulosa"], selected(page))
    row(page, "Katta").locator(".fr-thumb").click()
    row(page, "Hafta 2").locator(".fr-thumb").click(modifiers=["Shift"])
    check("shift click selects a range", selected(page) == ["Katta", "Kurs", "Hafta 1", "Hafta 2"], selected(page))

    # context menu → move two videos into Kurs / Hafta 2
    row(page, "Kirish").locator(".fr-thumb").click()
    row(page, "Xulosa").locator(".fr-thumb").click(modifiers=[MOD])
    row(page, "Xulosa").click(button="right")
    page.wait_for_selector("#finder-menu:not([hidden])")
    check("context menu items", page.is_visible('#finder-menu [data-act="move"]') and not page.is_visible('#finder-menu [data-act="rename"]'))
    page.click('#finder-menu [data-act="move"]')
    page.select_option("#finder-move-select", label="Kurs / Hafta 2")
    dialog_ok(page, "finder-move")
    wait_js(page, "!document.querySelector('#finder .fr[data-name=\"Kirish\"]')")
    check("move via menu", row(page, "Xulosa").count() == 0, status(page))

    # "…" menu → rename a folder
    open_menu_via_more(page, "Hafta 2")
    page.click('#finder-menu [data-act="rename"]')
    page.fill("#finder-rename-input", "Hafta 2 (yangi)")
    dialog_ok(page, "finder-rename")
    page.wait_for_selector('#finder .fr[data-name="Hafta 2 (yangi)"]')
    check("rename via … menu", row(page, "Hafta 2 (yangi)").locator(".fr-link").text_content() == "Hafta 2 (yangi)")

    # drag a video onto a folder row; a folder onto its own child is refused
    row(page, "Hafta 1").locator("[data-twisty]").click()
    page.wait_for_selector('#finder .fr[data-name="Hafta video 1"]')
    row(page, "Hafta video 1").drag_to(row(page, "Kurs"))
    page.wait_for_load_state("networkidle")
    time.sleep(0.5)
    moved = page.evaluate("""() => { const r = document.querySelector('#finder .fr[data-name="Hafta video 1"]');
        const k = document.querySelector('#finder .fr[data-name="Kurs"]'); return r && k ? r.dataset.parent === k.dataset.id : false; }""")
    check("drag video onto folder", moved, status(page))
    hid = row(page, "Hafta 1").get_attribute("data-id")
    row(page, "Hafta 1").drag_to(row(page, "Lab"))  # a folder into its own child: refused in the UI
    time.sleep(0.5)
    page.wait_for_load_state("networkidle")
    check("no drop into own child", row(page, "Lab").get_attribute("data-parent") == hid)
    # back to the top level: the first link of the path above the heading is the drop target
    row(page, "Hafta video 1").drag_to(page.locator('.crumbs a[data-drop-folder=""]'))
    try:
        wait_js(page, "(r => r && r.dataset.parent === '')(document.querySelector('#finder .fr[data-name=\"Hafta video 1\"]'))", timeout=10)
    except TimeoutError:
        pass
    check("drag onto the top level in the path", row(page, "Hafta video 1").get_attribute("data-parent") == "", status(page))

    # delete with confirmation (cancel first, then confirm)
    open_menu_via_more(page, "O'chiriladi")
    page.click('#finder-menu [data-act="delete"]')
    page.click("#finder-confirm button[value=cancel]")
    check("delete cancelled", row(page, "O'chiriladi").count() == 1)
    open_menu_via_more(page, "O'chiriladi")
    page.click('#finder-menu [data-act="delete"]')
    dialog_ok(page, "finder-confirm")
    wait_js(page, "!document.querySelector('#finder .fr[data-name=\"O\\'chiriladi\"]')")
    check("delete via menu", True, status(page))

    # sort by name, descending (header click), remembered after a reload
    page.click('#finder [data-sort="name"]')
    wait_js(page, "document.querySelector('#finder [role=columnheader][aria-sort]') && document.querySelector('#finder [role=columnheader][aria-sort]').getAttribute('aria-sort') === 'descending'")
    page.reload()
    wait_rows(page)
    n = names(page)
    check("sort desc remembered", n.index("Kurs") < n.index("Katta"), n[:4])
    page.click('#finder [data-sort="name"]')
    wait_js(page, "document.querySelector('#finder [role=columnheader][aria-sort]').getAttribute('aria-sort') === 'ascending'")

    # grid view, remembered
    page.click('.finder-bar [data-view="grid"]')
    page.wait_for_selector("ul#finder.fgrid")
    page.reload()
    wait_rows(page)
    check("grid remembered", page.locator("ul#finder.fgrid").count() == 1)
    shot(page, "grid-desktop-light")
    page.click('.finder-bar [data-view="list"]')
    page.wait_for_selector("div#finder.finder")

    # files dropped from the OS onto a folder row are queued in the upload widget
    page.evaluate("""() => {
        const r = document.querySelector('#finder .fr[data-name="Lab"]') || document.querySelector('#finder .fr[data-name="Kurs"]');
        const dt = new DataTransfer();
        dt.items.add(new File([new Uint8Array(4096)], "tashlangan.mp4", { type: "video/mp4" }));
        for (const type of ["dragenter", "dragover", "drop"]) {
          r.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: dt }));
        }
    }""")
    wait_js(page, "document.getElementById('finder-status').textContent.length > 0", timeout=10)
    ok = wait_js(page, "!document.getElementById('upload-widget').hidden", timeout=15)
    check("OS file drop queues an upload", ok is not None, status(page))


def keyboard_only(page):
    goto_videos(page)
    page.keyboard.press("Escape")
    for _ in range(80):
        page.keyboard.press("Tab")
        if page.evaluate("document.activeElement && document.activeElement.matches('#finder .fr')"):
            break
    check("Tab reaches the list", page.evaluate("document.activeElement.matches('#finder .fr')"))

    def active():
        return page.evaluate("document.activeElement.dataset.name || ''")

    page.keyboard.press("Home")
    check("Home", active() == "Katta", active())
    page.keyboard.press("ArrowDown")
    check("ArrowDown", active() == "Kurs" and selected(page) == ["Kurs"], active())
    if row(page, "Kurs").get_attribute("aria-expanded") == "true":
        page.keyboard.press("ArrowLeft")
    wait_js(page, "document.querySelector('#finder .fr[data-name=\"Kurs\"]').getAttribute('aria-expanded') === 'false'")
    page.keyboard.press("ArrowRight")
    page.wait_for_selector('#finder .fr[data-name="Hafta 1"]')
    check("ArrowRight expands", row(page, "Kurs").get_attribute("aria-expanded") == "true")
    page.keyboard.press("ArrowRight")
    check("ArrowRight goes to the first child", active() == "Hafta 1", active())
    if row(page, "Hafta 1").get_attribute("aria-expanded") == "true":
        page.keyboard.press("ArrowLeft")  # an expanded folder collapses first
        wait_js(page, "document.querySelector('#finder .fr[data-name=\"Hafta 1\"]').getAttribute('aria-expanded') === 'false'")
    page.keyboard.press("ArrowLeft")
    check("ArrowLeft goes to the parent", active() == "Kurs", active())
    page.keyboard.press("ArrowLeft")
    wait_js(page, "document.querySelector('#finder .fr[data-name=\"Kurs\"]').getAttribute('aria-expanded') === 'false'")
    check("ArrowLeft collapses", row(page, "Hafta 1").count() == 0)

    page.keyboard.press("End")
    last = active()
    page.keyboard.press("Shift+ArrowUp")
    check("Shift+ArrowUp extends", len(selected(page)) == 2, selected(page))

    # Space: quick look of a video; Escape closes and focus returns
    page.keyboard.press("End")
    page.keyboard.press("Space")
    wait_js(page, "document.getElementById('finder-ql').open")
    page.wait_for_selector("#finder-ql-body .ql")
    shot(page, "quicklook")
    page.keyboard.press("Escape")
    wait_js(page, "!document.getElementById('finder-ql').open")
    check("Space quick look, Escape returns focus", active() == last, active())

    # F2 rename
    page.keyboard.press("F2")
    wait_js(page, "document.getElementById('finder-rename').open")
    page.keyboard.press(f"{MOD}+a")
    page.keyboard.type(last + " (tahrir)")
    page.keyboard.press("Enter")
    page.wait_for_selector(f'#finder .fr[data-name="{last} (tahrir)"]')
    check("F2 rename", active() == last + " (tahrir)", active())

    # Delete: the confirmation starts on Cancel (safe default); Tab + Enter confirms
    page.keyboard.press("Delete")
    wait_js(page, "document.getElementById('finder-confirm').open")
    page.keyboard.press("Tab")
    page.keyboard.press("Enter")
    wait_js(page, f"!document.querySelector('#finder .fr[data-name=\"{last} (tahrir)\"]')")
    check("Delete with confirmation", page.evaluate("document.activeElement.matches('#finder .fr')"), active())

    # Enter opens a folder (boosted navigation), back returns
    page.keyboard.press("Home")
    page.keyboard.press("ArrowDown")
    page.keyboard.press("Enter")
    page.wait_for_url(lambda u: "folder=" in u)
    wait_rows(page)
    check("Enter opens the folder", page.title().startswith("Kurs") or "Kurs" in (page.text_content("h1") or ""), page.title())
    page.go_back()
    page.wait_for_url(lambda u: "folder=" not in u)
    wait_rows(page)


def viewer_checks(br):
    ctx = br.new_context(viewport={"width": 1366, "height": 900}, ignore_https_errors=True, locale="uz-UZ")
    page = login(ctx, VIEWER)
    goto_videos(page)
    check("viewer: no draggable rows", page.locator('#finder .fr[draggable="true"]').count() == 0)
    check("viewer: no edit actions", page.locator('#finder-menu [data-act="move"], #finder-menu [data-act="delete"], #finder-menu [data-act="rename"]').count() == 0)
    before = names(page)
    row(page, "Hafta video 1").first.drag_to(row(page, "Katta")) if row(page, "Hafta video 1").count() else None
    row(page, "Katta").locator(".fr-thumb").click()
    page.keyboard.press("Delete")
    time.sleep(0.5)
    check("viewer: Delete does nothing", page.locator("dialog[open]").count() == 0 and names(page) == before)
    # the server refuses a forged move as well
    st = page.evaluate("""() => fetch('/admin/items/move', {method: 'POST', headers: {'Content-Type': 'application/json',
        'X-CSRF-Token': document.querySelector('meta[name=csrf-token]').content},
        body: JSON.stringify({video_ids: [], folder_ids: [document.querySelector('#finder .fr').dataset.id], target: '',
        tenant_id: document.getElementById('finder').dataset.tenant})}).then(r => r.status)""")
    check("viewer: forged move is 403", st == 403, st)
    ctx.close()


SCROLL = """(step) => new Promise(resolve => {
  const times = []; let last = performance.now(); const t0 = last;
  function f(now) {
    times.push(now - last); last = now;
    window.scrollBy(0, step);
    const end = window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 2;
    if ((end && !document.querySelector('#finder .fr-more-row')) || now - t0 > 120000) {
      resolve({ times, rows: document.querySelectorAll('#finder .fr').length }); return;
    }
    requestAnimationFrame(f);
  }
  requestAnimationFrame(f);
})"""


def frame_stats(r, took=None):
    ts = sorted(r["times"][1:])
    n = len(ts)
    out = {"rows": r["rows"], "frames": n, "p50_ms": round(ts[n // 2], 1), "p95_ms": round(ts[int(n * 0.95)], 1),
           "frames_over_50ms": sum(1 for t in ts if t > 50), "max_ms": round(ts[-1], 1)}
    if took is not None:
        out["seconds"] = round(took, 1)
    return out


def five_thousand(page):
    goto_videos(page)
    href = row(page, "Katta").locator("a.fr-link").get_attribute("href")
    page.goto(BASE + href)
    wait_rows(page)
    first = page.locator("#finder .fr").count()
    check("first page is 200", first == 200, first)
    # 1) scroll fast to the end: the 24 further pages load on the way
    t0 = time.time()
    load = frame_stats(page.evaluate(SCROLL, 600), time.time() - t0)
    results["metrics"]["scroll_while_loading"] = load
    check("5,000 rows load while scrolling", load["rows"] == 5000, load)
    check("loading pages never freezes (every frame < 250 ms)", load["max_ms"] < 250, load)
    ids = page.eval_on_selector_all("#finder .fr", "els => new Set(els.map(e => e.dataset.id)).size")
    check("no duplicate rows", ids == 5000, ids)
    # 2) all 5,000 rows in the page: scroll from the top to the end again
    page.evaluate("window.scrollTo(0, 0)")
    time.sleep(1)
    steady = frame_stats(page.evaluate(SCROLL, 120))
    results["metrics"]["scroll_5000_rows"] = steady
    # Chrome and Firefox hold 60 fps. Playwright's Linux WebKit paints in software (no GPU, no
    # async scrolling like Safari): ~30 fps there with these rows, 16 ms for bare text rows.
    limit = 40 if BROWSER == "webkit" else 20
    check(f"scrolling 5,000 rows is smooth (p95 < {limit} ms)", steady["p95_ms"] < limit, steady)
    # selection on a long list still answers fast
    t = time.time()
    page.locator("#finder .fr").nth(4990).locator(".fr-thumb").click()
    page.keyboard.press(f"{MOD}+a")
    check("select all 5,000", len(selected(page)) == 5000, round(time.time() - t, 2))
    page.keyboard.press("Escape")


def screenshots(br, state):
    for scheme in ("light", "dark"):
        for name, vp, mobile in (("desktop", {"width": 1366, "height": 900}, False), ("mobile", {"width": 390, "height": 844}, True)):
            ctx = br.new_context(viewport=vp, ignore_https_errors=True, locale="uz-UZ", color_scheme=scheme, is_mobile=mobile and BROWSER != "firefox",
                                 has_touch=mobile, storage_state=state)  # the same session: no extra logins (rate limit)
            page = ctx.new_page()
            goto_videos(page)
            if row(page, "Kurs").get_attribute("aria-expanded") != "true":
                row(page, "Kurs").locator("[data-twisty]").click()
                page.wait_for_selector('#finder .fr[data-name="Hafta 1"]')
            if not mobile:
                row(page, "Hafta 1").locator(".fr-thumb").click()
                row(page, "Kurs").locator(".fr-thumb").click(modifiers=[MOD])
            page.mouse.move(0, 0)
            shot(page, f"{name}-{scheme}")
            if mobile:
                r = row(page, "Kurs")
                r.locator("[data-menu]").click()
                page.wait_for_selector("#finder-menu:not([hidden])")
                shot(page, f"{name}-{scheme}-menu")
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
                shot_csp[0] += 1  # compared with the number of screenshots below
                return
            errors.append(cur["step"] + ": " + m.text)
        page.on("console", on_console)
        page.on("pageerror", lambda e: errors.append(cur["step"] + ": " + str(e)))
        steps = [("mouse", lambda: mouse_only(page)), ("keyboard", lambda: keyboard_only(page)), ("5000", lambda: five_thousand(page)),
                 ("viewer", lambda: viewer_checks(br)), ("screenshots", lambda: screenshots(br, ctx.storage_state()))]
        for name, fn in steps:
            cur["step"] = name
            try:
                fn()
            except Exception as e:  # report and continue with the next part
                check(f"{name}: no exception", False, repr(e)[:400])
                shot(page, f"error-{name}")
        check("no console errors", not errors, errors[:5])
        check("no CSP refusals beyond the screenshots' own", shot_csp[0] <= shots_taken[0], f"{shot_csp[0]} refusals, {shots_taken[0]} screenshots")
        br.close()
    results["ok"] = all(c["ok"] for c in results["checks"].values())
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
