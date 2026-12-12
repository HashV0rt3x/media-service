/* Admin UI helpers (no inline handlers: strict CSP).
 *
 * The panel navigates with hx-boost (Phase 16): <body> stays, its content is swapped. So every
 * handler here is either delegated from document (works for any content) or runs from
 * htmx.onLoad for the new content; nothing binds to an element once and assumes it stays.
 */
(function () {
  "use strict";
  var root = document.documentElement;
  var body = document.body;
  var mobile = window.matchMedia("(max-width: 900px)");
  var VERSION = (document.querySelector('meta[name="asset-version"]') || {}).content || "";

  function onLoad(fn) {
    if (window.htmx) window.htmx.onLoad(fn);
    else document.addEventListener("DOMContentLoaded", function () { fn(document.body); });
  }

  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-copy]");
    if (!btn) return;
    var el = document.querySelector(btn.getAttribute("data-copy"));
    if (!el) return;
    var text = el.matches("input, textarea") ? el.value : el.textContent.replace(/\s+/g, el.id === "totp-key" ? "" : " ").trim();
    if (navigator.clipboard) {
      navigator.clipboard.writeText(text).then(function () { btn.classList.add("copied"); });
    }
  });
  // <select data-autosubmit> submits its (GET) form on change.
  document.addEventListener("change", function (e) {
    if (e.target.matches("select[data-autosubmit]")) e.target.form.requestSubmit();
  });

  // ---- video page: test links. Each click asks the server for a fresh short-lived URL and copies
  // it. Safari only allows clipboard writes inside the click, so it gets a promise of the text.
  function copyLater(textPromise) {
    if (navigator.clipboard && navigator.clipboard.write && window.ClipboardItem) {
      try {
        return navigator.clipboard.write([new ClipboardItem({
          "text/plain": textPromise.then(function (t) { return new Blob([t], { type: "text/plain" }); })
        })]);
      } catch (err) { /* older ClipboardItem without promises: fall through */ }
    }
    return textPromise.then(function (t) {
      return navigator.clipboard ? navigator.clipboard.writeText(t) : Promise.reject(new Error("no clipboard"));
    });
  }
  window.adminCopyLater = copyLater;
  document.addEventListener("submit", function (e) {
    var tlForm = e.target.closest("#tl-form");
    if (!tlForm) return;
    var kind = e.submitter && e.submitter.value;
    if (kind !== "embed" && kind !== "hls") return; // plain form submit
    e.preventDefault();
    var tl = function (id) { return document.getElementById(id); };
    var buttons = tlForm.querySelectorAll("button");
    buttons.forEach(function (b) { b.disabled = true; });
    tlForm.setAttribute("aria-busy", "true");
    tl("tl-status").textContent = tlForm.dataset.msgWorking;
    var data = new URLSearchParams(new FormData(tlForm));
    data.set("kind", kind);
    var req = fetch(tlForm.action, { method: "POST", body: data, credentials: "same-origin", headers: { "Accept": "application/json" } })
      .then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (d) {
          if (!r.ok || !d.url) throw new Error(d.error || tlForm.dataset.msgError);
          return d;
        });
      });
    var copied = copyLater(req.then(function (d) { return d.url; }));
    copied.catch(function () {}); // handled below
    req.then(function (d) {
      tl("tl-url").value = d.url;
      tl("tl-label").textContent = kind !== "hls" ? tlForm.dataset.labelEmbed
        : d.mode === "app" ? tlForm.dataset.labelHlsApp : tlForm.dataset.labelHls;
      tl("tl-exp").textContent = d.expires_text;
      tl("tl-exp").setAttribute("datetime", d.expires_at);
      tl("tl-result").hidden = false;
      tlForm.dataset.state = "generated";
      return copied.then(function () {
        tl("tl-status").textContent = tlForm.dataset.msgCopied;
        tlForm.dataset.state = "copied";
      }, function () {
        tl("tl-status").textContent = tlForm.dataset.msgCopyFailed;
        tl("tl-url").focus();
        tl("tl-url").select();
      });
    }).catch(function (err) {
      tl("tl-status").textContent = err.message;
      tlForm.dataset.state = "error";
    }).then(function () {
      buttons.forEach(function (b) { b.disabled = false; });
      tlForm.removeAttribute("aria-busy");
    });
  });

  // ---- invite page: the token travels in the URL fragment (never sent to a server or logged);
  // copy it into the form and drop it from the address bar / history.
  onLoad(function (el) {
    var inviteToken = el.querySelector && el.querySelector("input[data-invite-token]");
    if (inviteToken && location.hash.length > 1) {
      inviteToken.value = location.hash.slice(1);
      history.replaceState(null, "", location.pathname);
    }
  });

  // ---- preview player (video page). Scripts inside swapped content do not run (CSP and
  // htmx allowScriptTags=false), so the player is started from here: hls.js once, player.js for
  // every #player that appears. Leaving the page stops it.
  var hlsLoading = null;
  function script(src) {
    return new Promise(function (resolve, reject) {
      var s = document.createElement("script");
      s.src = src; s.onload = resolve; s.onerror = reject;
      document.head.appendChild(s);
    });
  }
  onLoad(function (el) {
    var p = el.id === "player" ? el : el.querySelector && el.querySelector("#player");
    if (!p || p.dataset.started) return;
    p.dataset.started = "1";
    hlsLoading = hlsLoading || (window.Hls ? Promise.resolve() : script("/embed/assets/hls.min.js?v=" + VERSION));
    hlsLoading.then(function () { return script("/embed/assets/player.js?v=" + VERSION + "&n=" + Date.now().toString(36)); })
      .catch(function () { /* the page shows the poster; a reload retries */ });
  });
  function stopPlayer() {
    var P = window.MSPlayer;
    if (!P || !document.getElementById("player")) return;
    try { if (P.flushQoE) P.flushQoE(); } catch (e) { /* ignore */ }
    try { var h = P.hls && P.hls(); if (h) h.destroy(); } catch (e) { /* ignore */ }
    try { P.video.pause(); P.video.removeAttribute("src"); P.video.load(); } catch (e) { /* ignore */ }
    window.MSPlayer = undefined;
  }
  window.adminStopPlayer = stopPlayer; // the Finder's quick look closes its player with this

  // ---- boosted navigation ----------------------------------------------------------------------
  var swappingPage = false;
  document.addEventListener("htmx:beforeSwap", function (e) {
    var d = e.detail;
    if (d.target !== body) return; // a partial update (filters, Finder children): nothing to do
    // Error pages (403, 404, 500) of a page navigation are full pages: show them like a normal
    // load would, instead of silently staying on the old page.
    if (d.xhr && d.xhr.status >= 400 && /text\/html/.test(d.xhr.getResponseHeader("Content-Type") || "")) {
      d.shouldSwap = true; d.isError = false;
    }
    if (d.shouldSwap) {
      swappingPage = true;
      stopPlayer();
      setDrawer(false, true);
    }
  });
  // Scroll position per history entry (htmx restores pages from the server: historyCacheSize 0).
  var SCROLL_KEY = "admin-scroll";
  function scrolls() { try { return JSON.parse(sessionStorage.getItem(SCROLL_KEY) || "{}"); } catch (e) { return {}; } }
  document.addEventListener("htmx:beforeHistorySave", function (e) {
    var m = scrolls();
    m[e.detail.path || (location.pathname + location.search)] = window.scrollY;
    var keys = Object.keys(m);
    if (keys.length > 50) delete m[keys[0]];
    try { sessionStorage.setItem(SCROLL_KEY, JSON.stringify(m)); } catch (err) { /* private mode */ }
  });
  var restoring = null;
  document.addEventListener("htmx:historyRestore", function (e) {
    restoring = scrolls()[e.detail.path || (location.pathname + location.search)] || 0;
    swappingPage = true;
  });
  document.addEventListener("htmx:afterSettle", function (e) {
    if (!swappingPage || (e.detail && e.detail.target !== body && restoring === null)) return;
    swappingPage = false;
    if (restoring !== null) { window.scrollTo(0, restoring); restoring = null; }
    else if (!location.hash) window.scrollTo(0, 0);
    // Move focus to the new page's content (keyboard and screen reader users start there; the
    // new <title> is announced with it). preventScroll: the position was set above.
    var main = document.getElementById("main");
    if (main) main.focus({ preventScroll: true });
  });

  // ---- mobile drawer -------------------------------------------------------------------------
  function setDrawer(open, quiet) {
    var sidebar = document.getElementById("sidebar");
    var opener = document.querySelector("[data-drawer-open]");
    var backdrop = document.querySelector(".backdrop");
    var mainCol = document.getElementById("main-col");
    body.classList.toggle("drawer-open", open);
    if (!sidebar || !opener) return;
    opener.setAttribute("aria-expanded", open ? "true" : "false");
    if (backdrop) backdrop.hidden = !open;
    if (mainCol) mainCol.inert = open; // keep keyboard/screen reader focus inside the drawer
    if (quiet) return;
    if (open) {
      var current = sidebar.querySelector('[aria-current="page"]') || sidebar.querySelector("a, button");
      if (current) current.focus();
    } else if (mobile.matches) {
      opener.focus();
    }
  }
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-drawer-open]")) setDrawer(true);
    else if (e.target.closest("[data-drawer-close]")) setDrawer(false);
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && body.classList.contains("drawer-open")) setDrawer(false);
  });
  mobile.addEventListener("change", function () { if (!mobile.matches) setDrawer(false, true); });

  // ---- collapsible desktop sidebar (remembered in a cookie so the server renders it) ---------
  document.addEventListener("click", function (e) {
    var toggle = e.target.closest("[data-sidebar-toggle]");
    if (!toggle) return;
    var collapsed = body.classList.toggle("sb-collapsed");
    toggle.setAttribute("aria-pressed", collapsed ? "true" : "false");
    document.cookie = "admin_sb=" + (collapsed ? "1" : "0") + "; Path=/admin; Max-Age=31536000; SameSite=Strict" +
      (location.protocol === "https:" ? "; Secure" : "");
  });

  // ---- light/dark theme (stored per user on the server) -------------------------------------
  var darkMQ = window.matchMedia("(prefers-color-scheme: dark)");
  function effectiveTheme() {
    var t = root.getAttribute("data-theme");
    if (t === "light" || t === "dark") return t;
    return darkMQ.matches ? "dark" : "light";
  }
  function syncThemeBtn() {
    var btn = document.querySelector("form[data-theme-form] button[name=theme]");
    if (btn) btn.value = effectiveTheme() === "dark" ? "light" : "dark";
  }
  darkMQ.addEventListener("change", syncThemeBtn);
  onLoad(syncThemeBtn);
  document.addEventListener("submit", function (e) {
    var themeForm = e.target.closest("form[data-theme-form]");
    if (!themeForm) return;
    e.preventDefault();
    var next = themeForm.querySelector("button[name=theme]").value;
    root.setAttribute("data-theme", next);
    var meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.setAttribute("content", next);
    syncThemeBtn();
    var data = new URLSearchParams();
    data.set("theme", next);
    fetch(themeForm.action, {
      method: "POST", credentials: "same-origin",
      headers: { "X-CSRF-Token": themeForm.elements._csrf.value, "X-Requested-With": "fetch",
        "Content-Type": "application/x-www-form-urlencoded" },
      body: data
    }).catch(function () { /* the page already switched; it is saved on the next toggle */ });
  });
})();
