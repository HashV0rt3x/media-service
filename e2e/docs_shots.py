"""Documentation page (docs-site/integration.html): screenshots and browser checks.

  MEDIA_BASE_URL=http://localhost:8000 E2E_SHOTS=/shots E2E_PAGE=/docs-site/integration.html \
      python3 e2e/docs_shots.py

Loads the page twice: from the API at /docs (with its hash-based CSP) and from the file itself
(offline). Checks: the CSP has no unsafe-inline and nothing is refused, no console errors, the page
makes no request other than itself, no horizontal scroll on a phone, every button and input has
an accessible name, WCAG AA (4.5:1) text contrast in light and dark, language and theme switches,
navigation search, copy buttons, the "Try it" values (sessionStorage only, never localStorage,
never sent) and the English twin of an Uzbek endpoint link. Screenshots: desktop and mobile,
light and dark, Uzbek and English.
"""

import json
import os
import sys

from playwright.sync_api import sync_playwright

from e2e_results import record

BASE = os.environ.get("MEDIA_BASE_URL", "http://localhost:8000").rstrip("/")
SHOTS = os.environ.get("E2E_SHOTS", "/shots")
PAGE_FILE = os.environ.get("E2E_PAGE", "/docs-site/integration.html")
# reduced motion: no smooth scrolling, so a screenshot right after an anchor jump is not mid-scroll
DESK = {"viewport": {"width": 1440, "height": 900}, "reduced_motion": "reduce"}
MOB = {"viewport": {"width": 390, "height": 844}, "device_scale_factor": 2, "is_mobile": True, "has_touch": True, "reduced_motion": "reduce"}
TEST_KEY = "msk_test_only_value"

results = {"checks": {}, "shots": []}
failures = []


def check(name, ok, detail=""):
    record(results, name, ok, detail)
    if not ok:
        failures.append(f"{name}: {detail}")


CONTRAST_JS = """() => {
  function rgb(c) { const m = c.match(/[\\d.]+/g).map(Number); return m; }
  function lum(c) { const [r, g, b] = rgb(c).slice(0, 3).map(v => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }); return 0.2126 * r + 0.7152 * g + 0.0722 * b; }
  function bg(el) { while (el) { const c = getComputedStyle(el).backgroundColor; if (c && rgb(c).length === 3 || (rgb(c)[3] || 0) > 0.5) return c; el = el.parentElement; } return getComputedStyle(document.body).backgroundColor; }
  const out = [];
  const sel = ["body", "p", ".summary", "main a", "main code", "pre code", ".dev-only", ".nav-empty", "#nav-list a", "th", "td", ".status", ".method", ".expect", ".brand-sub"];
  for (const s of sel) {
    for (const el of Array.from(document.querySelectorAll(s)).filter(e => e.offsetParent !== null).slice(0, 3)) {
      const fg = getComputedStyle(el).color, b = bg(el);
      const L1 = lum(fg), L2 = lum(b), ratio = (Math.max(L1, L2) + 0.05) / (Math.min(L1, L2) + 0.05);
      if (ratio < 4.5) out.push(s + " " + ratio.toFixed(2) + " " + fg + " on " + b);
    }
  }
  return out;
}"""

A11Y_JS = """() => {
  const bad = [];
  for (const el of document.querySelectorAll("button, input, a[href]")) {
    if (el.offsetParent === null && el.tagName !== "INPUT") continue;
    const name = (el.getAttribute("aria-label") || el.textContent || "").trim() ||
      (el.labels && el.labels.length ? el.labels[0].textContent.trim() : "");
    if (!name) bad.push(el.outerHTML.slice(0, 80));
  }
  return bad;
}"""


def no_hscroll(page):
    # Against the device width: mobile emulation widens innerWidth to fit wide content.
    vw = page.viewport_size["width"]
    return page.evaluate("""vw => document.documentElement.scrollWidth <= vw + 1 &&
      document.querySelector('main').getBoundingClientRect().right <= vw + 1""", vw)


def shot(page, name, full=False):
    path = os.path.join(SHOTS, name)
    page.screenshot(path=path, full_page=full)
    results["shots"].append(name)


def watch(page, own_url):
    log = {"errors": [], "foreign": []}
    page.on("console", lambda m: m.type == "error" and log["errors"].append(m.text))
    page.on("pageerror", lambda e: log["errors"].append(str(e)))
    page.on("request", lambda r: r.url.split("#")[0] != own_url and not r.url.startswith("data:") and log["foreign"].append(r.url))
    return log


def run(pw):
    browser = pw.chromium.launch()
    served = BASE + "/docs"
    offline = "file://" + PAGE_FILE

    # ---- served page: CSP, desktop light (uz), interactions
    ctx = browser.new_context(**DESK, color_scheme="light")
    ctx.grant_permissions(["clipboard-read", "clipboard-write"], origin=BASE)
    page = ctx.new_page()
    log = watch(page, served)
    resp = page.goto(served)
    csp = resp.headers.get("content-security-policy", "")
    check("served 200", resp.status == 200, str(resp.status))
    check("CSP hashes, no unsafe-inline", "'sha256-" in csp and "unsafe-inline" not in csp and "connect-src 'none'" in csp, csp)
    check("nosniff", resp.headers.get("x-content-type-options") == "nosniff")
    page.wait_for_timeout(300)
    check("script ran under the CSP", page.evaluate("() => document.querySelectorAll('.var[data-ph]').length > 0"))
    check("default language uz", page.get_attribute("html", "data-lang") == "uz")
    shot(page, "01-desktop-light-uz.png")
    check("contrast light", not page.evaluate(CONTRAST_JS), page.evaluate(CONTRAST_JS))
    check("accessible names", not page.evaluate(A11Y_JS), page.evaluate(A11Y_JS))

    # search
    page.fill("#nav-search", "webhook")
    vis = page.evaluate("() => Array.from(document.querySelectorAll('#nav-list li')).filter(li => li.offsetParent !== null).map(li => li.textContent.toLowerCase())")
    check("search filters", vis and all("webhook" in t for t in vis), json.dumps(vis[:5]))
    shot(page, "02-desktop-search-uz.png")
    page.fill("#nav-search", "zzzzqq")
    check("search empty state", page.is_visible("#nav-empty"))
    page.fill("#nav-search", "")

    # Try it: values only in sessionStorage and the page, never sent
    before = len(log["foreign"])
    page.fill('[data-tryit="BASE_URL"]', "https://media.example.com/")
    page.fill('[data-tryit="API_KEY"]', TEST_KEY)
    filled = page.evaluate("k => Array.from(document.querySelectorAll('.var[data-var=\"API_KEY\"]')).every(s => s.textContent === k)", TEST_KEY)
    check("try-it fills every example", filled)
    stor = page.evaluate("() => ({s: sessionStorage.getItem('docs-tryit-API_KEY'), l: JSON.stringify(localStorage)})")
    check("try-it in sessionStorage only", stor["s"] == TEST_KEY and TEST_KEY not in stor["l"], json.dumps(stor))
    check("base URL trailing slash trimmed", page.evaluate("() => sessionStorage.getItem('docs-tryit-BASE_URL')") == "https://media.example.com")
    page.goto(served + "#op-native-createVideo")
    page.wait_for_timeout(300)
    shot(page, "03-desktop-tryit-filled-uz.png")
    page.click("#op-native-createVideo .copy")
    clip = page.evaluate("() => navigator.clipboard.readText()")
    check("copy button copies the filled command", clip.startswith("curl -X POST") and TEST_KEY in clip, clip[:120])
    check("try-it never sent", len(log["foreign"]) == before, json.dumps(log["foreign"][before:]))
    page.click("#tryit-clear")
    check("try-it clear", page.evaluate("() => sessionStorage.length === 0 && document.querySelector('.var[data-var=\"API_KEY\"]').textContent === 'YOUR_API_KEY'"))

    # language switch, English twin of an Uzbek endpoint link
    page.click('[data-set-lang="en"]')
    check("language en", page.get_attribute("html", "data-lang") == "en" and not page.is_visible(".lang-uz"))
    page.goto("about:blank")  # a fresh load with a shared Uzbek link (language en is remembered)
    page.goto(served + "#op-native-createVideo")
    page.wait_for_timeout(300)
    check("uz anchor opens the English twin (load)", page.evaluate("() => location.hash") == "#en-op-native-createVideo",
          page.evaluate("() => location.hash"))
    page.evaluate("() => { location.hash = '#op-native-getVideo'; }")
    page.wait_for_timeout(300)
    check("uz anchor opens the English twin (hashchange)", page.evaluate("() => location.hash") == "#en-op-native-getVideo",
          page.evaluate("() => location.hash"))
    page.goto(served + "#en-op-native-createVideo")
    page.wait_for_timeout(300)
    shot(page, "04-desktop-light-en-reference.png")
    page.goto(served + "#en-webhooks")
    page.wait_for_timeout(300)
    shot(page, "05-desktop-light-en-webhooks.png")

    # theme button (stored), dark
    page.click("#theme-btn")
    check("theme button → dark", page.get_attribute("html", "data-theme") == "dark")
    page.goto(served + "#en-video-statuses")
    page.wait_for_timeout(300)
    shot(page, "06-desktop-dark-en-lifecycle.png")
    check("contrast dark", not page.evaluate(CONTRAST_JS), page.evaluate(CONTRAST_JS))
    page.goto(served + "#en-differences")
    page.wait_for_timeout(300)
    shot(page, "07-desktop-dark-en-differences.png")
    check("served: no console errors", not log["errors"], json.dumps(log["errors"][:5]))
    check("served: no other requests", not log["foreign"], json.dumps(log["foreign"][:5]))
    ctx.close()

    # ---- desktop dark from the system preference (uz)
    ctx = browser.new_context(**DESK, color_scheme="dark")
    page = ctx.new_page()
    log = watch(page, served)
    page.goto(served + "#uz-auth")
    page.wait_for_timeout(300)
    shot(page, "08-desktop-dark-uz.png")
    check("contrast dark (system)", not page.evaluate(CONTRAST_JS), page.evaluate(CONTRAST_JS))
    check("dark: no console errors", not log["errors"], json.dumps(log["errors"][:5]))
    ctx.close()

    # ---- mobile light and dark, both languages
    for scheme in ("light", "dark"):
        ctx = browser.new_context(**MOB, color_scheme=scheme)
        page = ctx.new_page()
        log = watch(page, served)
        page.goto(served)
        page.wait_for_timeout(300)
        check(f"mobile {scheme}: no horizontal scroll (uz)", no_hscroll(page))
        shot(page, f"{'09' if scheme == 'light' else '12'}-mobile-{scheme}-uz.png")
        page.click("#menu-btn")
        check(f"mobile {scheme}: drawer opens", page.get_attribute("#menu-btn", "aria-expanded") == "true" and page.is_visible("#nav-search"))
        shot(page, f"{'10' if scheme == 'light' else '13'}-mobile-{scheme}-nav.png")
        page.keyboard.press("Escape")
        page.click('[data-set-lang="en"]')
        page.goto(served + "#en-op-native-createVideo")
        page.wait_for_timeout(300)
        check(f"mobile {scheme}: no horizontal scroll (en, reference)", no_hscroll(page))
        shot(page, f"{'11' if scheme == 'light' else '14'}-mobile-{scheme}-en-reference.png")
        check(f"mobile {scheme}: no console errors", not log["errors"], json.dumps(log["errors"][:5]))
        ctx.close()

    # ---- offline: the file on its own
    if os.path.exists(PAGE_FILE):
        ctx = browser.new_context(**DESK, color_scheme="light")
        page = ctx.new_page()
        log = watch(page, offline)
        page.goto(offline)
        page.wait_for_timeout(300)
        check("offline: script runs", page.evaluate("() => document.querySelectorAll('.var[data-ph]').length > 0"))
        check("offline: no other requests", not log["foreign"], json.dumps(log["foreign"][:5]))
        check("offline: no console errors", not log["errors"], json.dumps(log["errors"][:5]))
        ctx.close()
    else:
        check("offline page present", False, PAGE_FILE)
    browser.close()


with sync_playwright() as pw:
    run(pw)
results["ok"] = not failures
print(json.dumps(results, indent=1, ensure_ascii=False))
if failures:
    print("FAILED:\n  " + "\n  ".join(failures), file=sys.stderr)
    sys.exit(1)
