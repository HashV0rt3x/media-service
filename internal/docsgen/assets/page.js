/* media-service documentation page: language, theme, navigation search, copy buttons and the
   "Try it" variables. Nothing is ever sent over the network; Try-it values live in
   sessionStorage of this tab only. */
(function () {
  "use strict";
  var root = document.documentElement;
  var store = {
    get: function (s, k) { try { return window[s].getItem(k); } catch (e) { return null; } },
    set: function (s, k, v) { try { if (v === null) window[s].removeItem(k); else window[s].setItem(k, v); } catch (e) { /* blocked */ } }
  };

  // ---- language
  function setLang(l, remember) {
    if (l !== "uz" && l !== "en") return;
    root.setAttribute("data-lang", l);
    root.setAttribute("lang", l);
    document.querySelectorAll("[data-set-lang]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-set-lang") === l)); });
    if (remember) store.set("localStorage", "docs-lang", l);
    filterNav();
  }
  document.querySelectorAll("[data-set-lang]").forEach(function (b) {
    b.addEventListener("click", function () { setLang(b.getAttribute("data-set-lang"), true); });
  });
  var saved = store.get("localStorage", "docs-lang");
  if (location.hash.indexOf("#en-") === 0) saved = "en";
  if (saved) setLang(saved, false);
  // A link to an Uzbek anchor (#op-native-createVideo, #uz-webhooks) opened while reading English
  // goes to the English twin of the same place, when there is one.
  function followHash() {
    var id = location.hash.slice(1), t = null;
    if (root.getAttribute("data-lang") !== "en" || !id) return;
    if (id.indexOf("uz-") === 0) t = "en-" + id.slice(3);
    else if (id.indexOf("op-") === 0) t = "en-" + id;
    var el = t && document.getElementById(t);
    if (el) { history.replaceState(null, "", "#" + t); el.scrollIntoView(); }
  }
  window.addEventListener("hashchange", followHash);
  followHash();

  // ---- theme
  var theme = store.get("localStorage", "docs-theme");
  if (theme === "light" || theme === "dark") root.setAttribute("data-theme", theme);
  document.getElementById("theme-btn").addEventListener("click", function () {
    var cur = root.getAttribute("data-theme") || (window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light");
    var next = cur === "dark" ? "light" : "dark";
    root.setAttribute("data-theme", next);
    store.set("localStorage", "docs-theme", next);
  });

  // ---- navigation (mobile drawer, search, current section)
  var nav = document.getElementById("nav");
  var menu = document.getElementById("menu-btn");
  menu.addEventListener("click", function () {
    var open = !nav.classList.contains("open");
    nav.classList.toggle("open", open);
    menu.setAttribute("aria-expanded", String(open));
  });
  nav.addEventListener("click", function (e) {
    if (e.target.closest("a") && nav.classList.contains("open")) { nav.classList.remove("open"); menu.setAttribute("aria-expanded", "false"); }
  });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && nav.classList.contains("open")) { nav.classList.remove("open"); menu.setAttribute("aria-expanded", "false"); menu.focus(); }
  });
  function filterNav() { // also called by setLang() above, before this section has run
    var search = document.getElementById("nav-search");
    var q = (search.value || "").trim().toLowerCase();
    var lang = root.getAttribute("data-lang");
    var shown = 0;
    document.querySelectorAll("#nav-list li").forEach(function (li) {
      var ok = li.classList.contains("l-" + lang) && (q === "" || li.textContent.toLowerCase().indexOf(q) >= 0) &&
        (q !== "" || !li.classList.contains("lvl3"));
      li.hidden = !ok;
      if (ok) shown++;
    });
    document.getElementById("nav-empty").hidden = shown > 0;
  }
  document.getElementById("nav-search").addEventListener("input", filterNav);
  filterNav();
  if ("IntersectionObserver" in window) {
    var links = {};
    document.querySelectorAll("#nav-list a").forEach(function (a) { links[a.getAttribute("href").slice(1)] = a; });
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (en) {
        if (!en.isIntersecting || !links[en.target.id]) return;
        document.querySelectorAll('#nav-list a[aria-current="true"]').forEach(function (a) { a.removeAttribute("aria-current"); });
        links[en.target.id].setAttribute("aria-current", "true");
      });
    }, { rootMargin: "-20% 0px -70% 0px" });
    Object.keys(links).forEach(function (id) { var el = document.getElementById(id); if (el) io.observe(el); });
  }

  // ---- copy buttons
  document.addEventListener("click", function (e) {
    var btn = e.target.closest(".copy");
    if (!btn) return;
    var code = btn.closest(".code").querySelector("pre code");
    var text = code ? code.textContent : "";
    var done = function () { btn.classList.add("done"); btn.textContent = "✓"; setTimeout(function () { btn.classList.remove("done"); btn.textContent = "⧉"; }, 1500); };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done, function () { fallback(text); done(); });
    } else { fallback(text); done(); }
  });
  function fallback(text) {
    var ta = document.createElement("textarea");
    ta.value = text; ta.setAttribute("readonly", ""); ta.className = "sr";
    document.body.appendChild(ta); ta.select();
    try { document.execCommand("copy"); } catch (e) { /* ignore */ }
    document.body.removeChild(ta);
  }

  // ---- Try it: fill variables into the examples (this tab only)
  var spans = document.querySelectorAll(".var[data-var]");
  spans.forEach(function (s) { s.setAttribute("data-ph", s.textContent); });
  function fill(name, value) {
    spans.forEach(function (s) {
      if (s.getAttribute("data-var") === name) s.textContent = value || s.getAttribute("data-ph");
    });
  }
  var inputs = document.querySelectorAll("[data-tryit]");
  inputs.forEach(function (inp) {
    var name = inp.getAttribute("data-tryit");
    var v = store.get("sessionStorage", "docs-tryit-" + name);
    if (v) { inp.value = v; fill(name, v); }
    inp.addEventListener("input", function () {
      var val = inp.value.trim();
      if (name === "BASE_URL") val = val.replace(/\/+$/, "");
      store.set("sessionStorage", "docs-tryit-" + name, val || null);
      fill(name, val);
    });
  });
  document.getElementById("tryit-clear").addEventListener("click", function () {
    inputs.forEach(function (inp) {
      var name = inp.getAttribute("data-tryit");
      inp.value = "";
      store.set("sessionStorage", "docs-tryit-" + name, null);
      fill(name, "");
    });
  });
})();
