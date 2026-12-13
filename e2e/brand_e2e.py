"""Brand e2e (Phase 19), one browser per run: the name and the logo come from config, and a logo
opened directly cannot run script. Runs with a custom brand:

  BRAND_NAME="Sinov Markaz" BRAND_LOGO_FILE=$PWD/e2e/brand_probe.svg E2E_ARGS="Sinov Markaz" \\
    e2e/run_admin_stack.sh e2e/brand_e2e.py

brand_probe.svg tries to navigate to /admin/brand-probe-ran from a <script> and from onload.
Opened directly (a top-level document) under the logo's policy (sandbox, default-src 'none'),
neither runs. As a control, the same bytes served without that policy (a Playwright route) do
navigate, which shows the probe would notice.
"""

import json
import os
import re
import sys
import time

from playwright.sync_api import sync_playwright

from finder_e2e import BASE, BROWSER, check, results

NAME = os.environ.get("E2E_ARGS", "")
POLICY = "default-src 'none'; style-src 'unsafe-inline'; sandbox"


def main():
    probe_hits = []
    with sync_playwright() as p:
        bt = {"chrome": p.chromium, "firefox": p.firefox, "webkit": p.webkit}[BROWSER]
        br = bt.launch(channel="chrome") if BROWSER == "chrome" else bt.launch()
        ctx = br.new_context(ignore_https_errors=True, locale="uz-UZ")
        ctx.on("request", lambda r: "/admin/brand-probe-ran" in r.url and probe_hits.append(r.url))
        page = ctx.new_page()

        page.goto(BASE + "/admin/login")
        page.wait_for_load_state("networkidle")
        check("title ends with the brand", page.title().endswith(" · " + NAME), page.title())
        wordmark = page.evaluate("""() => { const t = document.querySelector('.brand-text');
            return t ? [t.textContent, getComputedStyle(t).textTransform] : null; }""")
        check("wordmark is the brand, lowercased by CSS", wordmark == [NAME, "lowercase"], wordmark)
        text = page.inner_text("body")
        stale = [n for n in ("Oqim", "media-service") if re.search(r"(?i)(?<![\w-])" + re.escape(n) + r"(?![\w-])", text)]
        check("neither the default brand nor the old product name is on the page", not stale, stale)
        logo = page.evaluate("""() => { const i = document.querySelector('img.brand-logo');
            return i ? [i.getAttribute('src'), i.complete && i.naturalWidth > 0] : null; }""")
        check("logo loads from /admin/brand/logo", logo is not None and logo[0].startswith("/admin/brand/logo?v=") and logo[1], logo)
        icon = page.evaluate("() => (document.querySelector('link[rel=icon]') || {}).href || ''")
        check("favicon from /admin/brand/icon", icon.startswith(BASE + "/admin/brand/icon?v="), icon)
        time.sleep(1)
        check("the logo as an image runs nothing", not probe_hits, probe_hits)

        resp = page.goto(BASE + "/admin/brand/logo")
        time.sleep(2)
        hdr = resp.headers
        check("opened directly: the logo's policy and nosniff",
              hdr.get("content-security-policy") == POLICY and hdr.get("x-content-type-options") == "nosniff"
              and hdr.get("content-type") == "image/svg+xml", {k: hdr.get(k) for k in ("content-security-policy", "x-content-type-options", "content-type")})
        check("opened directly: neither the script nor onload runs", not probe_hits and page.url == BASE + "/admin/brand/logo",
              f"{probe_hits} {page.url}")

        with open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "brand_probe.svg"), "rb") as f:
            body = f.read()
        ctx.route(BASE + "/admin/brand-probe-control.svg", lambda route: route.fulfill(status=200, body=body, content_type="image/svg+xml"))
        page.goto(BASE + "/admin/brand-probe-control.svg")
        end = time.time() + 10
        while not probe_hits and time.time() < end:
            time.sleep(0.2)
        check("control: without the policy the probe runs", bool(probe_hits), probe_hits)
        br.close()
    results["ok"] = all(c["ok"] for c in results["checks"].values())
    print(json.dumps(results, indent=2))
    sys.exit(0 if results["ok"] else 1)


if __name__ == "__main__":
    main()
