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

  // [data-copy="#id"] copies the element's text. The button's label says what happened and
  // #copy-status announces it; when the browser refuses, the text is selected for Ctrl+C.
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-copy]");
    if (!btn) return;
    var el = document.querySelector(btn.getAttribute("data-copy"));
    if (!el) return;
    var text = el.matches("input, textarea") ? el.value : el.textContent.replace(/\s+/g, el.id === "totp-key" ? "" : " ").trim();
    var status = document.getElementById("copy-status");
    var label = btn.querySelector("span") || btn;
    if (!btn.dataset.label) btn.dataset.label = label.textContent;
    var done = function (ok) {
      btn.classList.toggle("copied", ok);
      btn.classList.toggle("copy-failed", !ok);
      var msg = status ? status.dataset[ok ? "msgCopied" : "msgFailed"] : "";
      label.textContent = msg || btn.dataset.label;
      if (status) {
        status.textContent = "";
        status.textContent = ok ? msg : status.dataset.msgFailedHelp;
      }
      if (ok) return;
      if (el.matches("input, textarea")) {
        el.focus();
        el.select();
      } else {
        var range = document.createRange();
        range.selectNodeContents(el);
        var sel = window.getSelection();
        sel.removeAllRanges();
        sel.addRange(range);
      }
    };
    var write;
    try {
      write = navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject(new Error("no clipboard"));
    } catch (err) {
      write = Promise.reject(err);
    }
    write.then(function () { done(true); }, function () { done(false); });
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

  // ---- 2FA code (sign-in): the real field lies invisible over six boxes that show its digits,
  // so typing, deleting, password managers and the form itself work as for any field.
  function otpSync(field) {
    var digits = field.value.replace(/\D/g, "").slice(0, 6);
    if (digits !== field.value) field.value = digits;
    var boxes = field.parentNode.querySelectorAll(".otp-boxes span");
    for (var i = 0; i < boxes.length; i++) {
      boxes[i].textContent = digits.charAt(i);
      boxes[i].classList.toggle("cur", i === Math.min(digits.length, boxes.length - 1));
    }
  }
  function otpField(e) { return e.target.matches && e.target.matches("[data-otp] input") ? e.target : null; }
  onLoad(function (el) {
    var list = el.querySelectorAll ? el.querySelectorAll("[data-otp]") : [];
    for (var i = 0; i < list.length; i++) {
      list[i].classList.add("js");
      otpSync(list[i].querySelector("input"));
    }
  });
  document.addEventListener("input", function (e) { var f = otpField(e); if (f) otpSync(f); });
  document.addEventListener("paste", function (e) {
    var f = otpField(e);
    var digits = f && e.clipboardData ? e.clipboardData.getData("text").replace(/\D/g, "") : "";
    if (!digits) return;
    e.preventDefault(); // maxlength would cut a pasted "123 456" to "123 45"
    f.value = digits.slice(0, 6);
    otpSync(f);
  });
  // The text is invisible, so a click must not put the caret between digits: it goes to the end.
  document.addEventListener("click", function (e) {
    var f = otpField(e);
    if (f) f.setSelectionRange(f.value.length, f.value.length);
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
    var restored = restoring !== null;
    if (restored) { window.scrollTo(0, restoring); restoring = null; }
    else if (!location.hash) window.scrollTo(0, 0);
    var main = document.getElementById("main"), active = document.activeElement;
    if (!main) return;
    // The focus is already inside the new page: htmx has just focused its [autofocus] field, or
    // the user got there first (the settle comes 20 ms after the swap) and may be typing. Taking
    // the focus away now sends the next keys to <main>: the 2FA code typed right after "Enable"
    // was lost that way and the form, its field empty, was never sent. Keep it, in view.
    if (active && active !== main && main.contains(active)) {
      if (!restored) active.scrollIntoView({ block: "nearest" });
      return;
    }
    // Otherwise move focus to the new page's content (keyboard and screen reader users start
    // there; the new <title> is announced with it). preventScroll: the position was set above.
    main.focus({ preventScroll: true });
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

  // ---- popovers (details.pop: new folder, folder actions, filters, track forms) ---------------
  // One open at a time: a click outside closes them (not one showing an upload's progress);
  // Escape inside closes it and focus goes back to its button.
  document.addEventListener("click", function (e) {
    var inside = e.target.closest && e.target.closest("details.pop");
    var open = document.querySelectorAll("details.pop[open]");
    for (var i = 0; i < open.length; i++) {
      if (open[i] !== inside && !open[i].querySelector("progress:not([hidden])")) open[i].open = false;
    }
  });
  document.addEventListener("keydown", function (e) {
    var d = e.key === "Escape" && e.target.closest && e.target.closest("details.pop[open]");
    if (!d) return;
    d.open = false;
    var s = d.querySelector("summary");
    if (s) s.focus();
  });

  // ---- collapsible desktop sidebar: ui_prefs.sidebar_collapsed (Phase 19) ---------------------
  // The previous release kept this in the admin_sb cookie; the server still reads it for one
  // release. Once the preference is saved the cookie goes. A 400 means a server that does not
  // know the key (rolled back to that release): then the cookie keeps the state, silently.
  function legacySidebarCookie(value) {
    document.cookie = "admin_sb=" + (value || "") + "; Path=/admin; SameSite=Strict; Max-Age=" + (value ? 31536000 : 0) +
      (location.protocol === "https:" ? "; Secure" : "");
  }
  document.addEventListener("click", function (e) {
    var toggle = e.target.closest("[data-sidebar-toggle]");
    if (!toggle) return;
    var collapsed = body.classList.toggle("sb-collapsed");
    var label = toggle.getAttribute(collapsed ? "data-label-expand" : "data-label-collapse");
    toggle.setAttribute("aria-expanded", collapsed ? "false" : "true");
    toggle.setAttribute("aria-label", label);
    toggle.setAttribute("title", label);
    var csrf = (document.querySelector('meta[name="csrf-token"]') || {}).content || "";
    fetch("/admin/account/prefs", {
      method: "POST", credentials: "same-origin", body: JSON.stringify({ sidebar_collapsed: collapsed }),
      headers: { "Content-Type": "application/json", "Accept": "application/json", "X-CSRF-Token": csrf }
    }).then(function (r) {
      if (r.ok) legacySidebarCookie("");
      else if (r.status === 400) legacySidebarCookie(collapsed ? "1" : "0");
    }).catch(function () { /* the page already switched; the next toggle saves it */ });
  });

  // ---- theme: System / Light / Dark on the Account page (stored per user on the server) ------
  document.addEventListener("submit", function (e) {
    var form = e.target.closest("form[data-theme-form]");
    var btn = e.submitter;
    if (!form || !btn || btn.name !== "theme") return; // without a chosen button the form posts normally
    e.preventDefault();
    var next = btn.value;
    root.setAttribute("data-theme", next);
    var meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.setAttribute("content", next === "system" ? "light dark" : next);
    form.querySelectorAll("button[name=theme]").forEach(function (b) { b.setAttribute("aria-pressed", b === btn ? "true" : "false"); });
    var data = new URLSearchParams();
    data.set("theme", next);
    fetch(form.action, {
      method: "POST", credentials: "same-origin",
      headers: { "X-CSRF-Token": form.elements._csrf.value, "X-Requested-With": "fetch",
        "Content-Type": "application/x-www-form-urlencoded" },
      body: data
    }).catch(function () { /* the page already switched; it is saved on the next choice */ });
  });
})();
