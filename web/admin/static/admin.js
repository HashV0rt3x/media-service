/* Admin UI helpers (no inline handlers: strict CSP). */
(function () {
  "use strict";
  var root = document.documentElement;
  var body = document.body;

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
  var tlForm = document.getElementById("tl-form");
  if (tlForm) {
    var tl = function (id) { return document.getElementById(id); };
    tlForm.addEventListener("submit", function (e) {
      var kind = e.submitter && e.submitter.value;
      if (kind !== "embed" && kind !== "hls") return; // plain form submit
      e.preventDefault();
      var buttons = tlForm.querySelectorAll("button");
      buttons.forEach(function (b) { b.disabled = true; });
      tlForm.setAttribute("aria-busy", "true");
      tl("tl-status").textContent = tlForm.dataset.msgWorking;
      var body = new URLSearchParams(new FormData(tlForm));
      body.set("kind", kind);
      var req = fetch(tlForm.action, { method: "POST", body: body, credentials: "same-origin", headers: { "Accept": "application/json" } })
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
        tl("tl-label").textContent = kind === "hls" ? tlForm.dataset.labelHls : tlForm.dataset.labelEmbed;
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
  }

  // ---- invite page: the token travels in the URL fragment (never sent to a server or logged);
  // copy it into the form and drop it from the address bar / history.
  var inviteToken = document.querySelector("input[data-invite-token]");
  if (inviteToken && location.hash.length > 1) {
    inviteToken.value = location.hash.slice(1);
    history.replaceState(null, "", location.pathname);
  }

  // ---- mobile drawer -------------------------------------------------------------------------
  var sidebar = document.getElementById("sidebar");
  var opener = document.querySelector("[data-drawer-open]");
  var backdrop = document.querySelector(".backdrop");
  var mainCol = document.getElementById("main-col");
  var mobile = window.matchMedia("(max-width: 900px)");

  function setDrawer(open) {
    if (!sidebar || !opener) return;
    body.classList.toggle("drawer-open", open);
    opener.setAttribute("aria-expanded", open ? "true" : "false");
    if (backdrop) backdrop.hidden = !open;
    if (mainCol) mainCol.inert = open; // keep keyboard/screen reader focus inside the drawer
    if (open) {
      var current = sidebar.querySelector('[aria-current="page"]') || sidebar.querySelector("a, button");
      if (current) current.focus();
    } else if (mobile.matches) {
      opener.focus();
    }
  }
  if (opener) opener.addEventListener("click", function () { setDrawer(true); });
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-drawer-close]")) setDrawer(false);
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && body.classList.contains("drawer-open")) setDrawer(false);
  });
  mobile.addEventListener("change", function () { if (!mobile.matches) setDrawer(false); });

  // ---- collapsible desktop sidebar (remembered in a cookie so the server renders it) ---------
  var toggle = document.querySelector("[data-sidebar-toggle]");
  if (toggle) {
    toggle.addEventListener("click", function () {
      var collapsed = body.classList.toggle("sb-collapsed");
      toggle.setAttribute("aria-pressed", collapsed ? "true" : "false");
      document.cookie = "admin_sb=" + (collapsed ? "1" : "0") + "; Path=/admin; Max-Age=31536000; SameSite=Strict" +
        (location.protocol === "https:" ? "; Secure" : "");
    });
  }

  // ---- light/dark theme (stored per user on the server) -------------------------------------
  var themeForm = document.querySelector("form[data-theme-form]");
  var darkMQ = window.matchMedia("(prefers-color-scheme: dark)");
  function effectiveTheme() {
    var t = root.getAttribute("data-theme");
    if (t === "light" || t === "dark") return t;
    return darkMQ.matches ? "dark" : "light";
  }
  if (themeForm) {
    var themeBtn = themeForm.querySelector("button[name=theme]");
    var syncBtn = function () { themeBtn.value = effectiveTheme() === "dark" ? "light" : "dark"; };
    syncBtn();
    darkMQ.addEventListener("change", syncBtn);
    themeForm.addEventListener("submit", function (e) {
      e.preventDefault();
      var next = themeBtn.value;
      root.setAttribute("data-theme", next);
      var meta = document.querySelector('meta[name="color-scheme"]');
      if (meta) meta.setAttribute("content", next);
      syncBtn();
      var data = new URLSearchParams();
      data.set("theme", next);
      fetch(themeForm.action, {
        method: "POST", credentials: "same-origin",
        headers: { "X-CSRF-Token": themeForm.elements._csrf.value, "X-Requested-With": "fetch",
          "Content-Type": "application/x-www-form-urlencoded" },
        body: data
      }).catch(function () { /* the page already switched; it is saved on the next toggle */ });
    });
  }
})();
