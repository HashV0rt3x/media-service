/* Finder list of the Videos page (Phase 16): folders and videos in one tree. Phase 17 adds the
 * card views: a grid (card size S/M/L/XL) and a gallery (a stage with the player and details
 * above a horizontal strip of cards); selection, keyboard, menu and drag-and-drop are shared.
 *
 * Mouse: click selects (Shift: range, Cmd/Ctrl: toggle), double-click or the name opens, the
 * triangle expands, "…" or right-click opens the menu, drag moves (editors), dropping files
 * from the OS uploads into that folder. Keyboard: arrows move, Right/Left expand/collapse,
 * Enter opens, Space previews, Delete deletes (with a confirmation), F2 renames, Shift+F10 or
 * the menu key opens the menu, Ctrl/Cmd+A selects all.
 *
 * Everything is delegated from document, because the list is replaced by htmx (filters, sort,
 * boosted navigation). The server checks every permission again; the UI only hides what the
 * role cannot do.
 */
(function () {
  "use strict";
  var csrf = (document.querySelector('meta[name="csrf-token"]') || {}).content || "";
  var narrow = window.matchMedia("(max-width: 640px)");

  function finder() { return document.getElementById("finder"); }
  function fmt(s, vars) { return String(s || "").replace(/\{(\w+)\}/g, function (m, k) { return vars && k in vars ? vars[k] : m; }); }
  function rowsOf(f) { return Array.prototype.slice.call(f.querySelectorAll(".fr")); }
  function isList(f) { return f.dataset.mode === "list"; }
  function isGallery(f) { return f.dataset.mode === "gallery"; }
  function isColumns(f) { return f.dataset.mode === "columns"; }
  function level(r) { return parseInt(r.getAttribute("aria-level") || "1", 10); }
  function selected(f) { return rowsOf(f).filter(function (r) { return r.getAttribute("aria-selected") === "true"; }); }
  function canEdit(f) { return f.dataset.canEdit === "true"; }
  function status(text) { var s = document.getElementById("finder-status"); if (s) s.textContent = text || ""; }

  function postJSON(url, obj) {
    return fetch(url, {
      method: "POST", credentials: "same-origin", body: JSON.stringify(obj),
      headers: { "Content-Type": "application/json", "Accept": "application/json", "X-CSRF-Token": csrf }
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, status: r.status, body: d }; });
    });
  }
  function postForm(url, data) {
    return fetch(url, {
      method: "POST", credentials: "same-origin", body: new URLSearchParams(data),
      headers: { "Accept": "application/json", "X-CSRF-Token": csrf }
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (d) { return { ok: r.ok, status: r.status, body: d }; });
    });
  }
  function savePrefs(obj) { return postJSON("/admin/account/prefs", obj).catch(function () { return { ok: false }; }); }
  function reloadResults() {
    // HX-Target "results": the server renders the list only (same URL, so the filters stay)
    return window.htmx.ajax("GET", location.pathname + location.search, { target: "#results", swap: "innerHTML" });
  }

  // ---- focus and selection ---------------------------------------------------------------------
  var anchorId = "";
  function focusRow(f, r, keepScroll) {
    if (!r) return;
    rowsOf(f).forEach(function (x) { if (x !== r && x.tabIndex !== -1) x.tabIndex = -1; });
    r.tabIndex = 0;
    r.focus({ preventScroll: !!keepScroll });
    if (!keepScroll && r.scrollIntoView) r.scrollIntoView({ block: "nearest" });
  }
  function setSel(r, on) { r.setAttribute("aria-selected", on ? "true" : "false"); }
  function selectOnly(f, r) {
    rowsOf(f).forEach(function (x) { setSel(x, x === r); });
    anchorId = r ? r.dataset.id : "";
    announce(f);
    if (r && isGallery(f)) galShow(f, r);
  }
  function selectRange(f, r) {
    var all = rowsOf(f), a = all.findIndex(function (x) { return x.dataset.id === anchorId; }), b = all.indexOf(r);
    if (a < 0) { selectOnly(f, r); return; }
    var lo = Math.min(a, b), hi = Math.max(a, b);
    all.forEach(function (x, i) { setSel(x, i >= lo && i <= hi); });
    announce(f);
  }
  function toggle(f, r) {
    setSel(r, r.getAttribute("aria-selected") !== "true");
    anchorId = r.dataset.id;
    announce(f);
  }
  function announce(f) {
    var n = selected(f).length;
    status(n > 1 ? fmt(f.dataset.msgSelected, { n: n }) : "");
    if (isColumns(f)) colSync(f);
  }
  function current(f) { return f.querySelector('.fr[tabindex="0"]') || selected(f)[0] || rowsOf(f)[0]; }

  window.htmx.onLoad(function (el) {
    // htmx:load fires for every inserted row too (200 per page): only a new list needs work
    if (el.id !== "finder" && !(el.querySelector && el.querySelector("#finder"))) return;
    var f = finder();
    var first = f && f.querySelector(".fr");
    if (first && !f.querySelector('.fr[tabindex="0"]')) first.tabIndex = 0;
    if (f && isColumns(f)) { colWatch(f); colRestore(f); }
    if (f && isGallery(f) && !selected(f).length) {
      var v = f.querySelector('.fr[data-kind="video"]') || first;
      if (v) { galShown = ""; selectOnly(f, v); f.querySelectorAll(".fr").forEach(function (x) { x.tabIndex = x === v ? 0 : -1; }); }
    }
  });

  // ---- open, expand, collapse ------------------------------------------------------------------
  function open(r) {
    var a = r && r.querySelector("a[href]");
    if (a) a.click(); // a boosted link: history, title and focus like any navigation
  }
  function descendants(r) {
    var out = [], lv = level(r), n = r.nextElementSibling;
    while (n && n.hasAttribute("aria-level") && level(n) > lv) { out.push(n); n = n.nextElementSibling; }
    return out;
  }
  function collapse(f, r) {
    if (r.getAttribute("aria-expanded") !== "true") return;
    var focusInside = descendants(r).some(function (d) { return d.contains(document.activeElement); });
    descendants(r).forEach(function (d) { d.remove(); });
    r.setAttribute("aria-expanded", "false");
    if (focusInside) focusRow(f, r);
    savePrefs({ collapse: r.dataset.id });
  }
  function expand(f, r) {
    if (r.getAttribute("aria-expanded") !== "false" || r.getAttribute("aria-busy") === "true") return Promise.resolve();
    r.setAttribute("aria-busy", "true");
    return fetch(r.dataset.childrenUrl, { credentials: "same-origin", headers: { "HX-Request": "true" } })
      .then(function (res) {
        if (res.redirected || !res.ok) throw new Error(String(res.status));
        return res.text();
      })
      .then(function (html) {
        var t = document.createElement("template");
        t.innerHTML = html;
        var nodes = Array.prototype.slice.call(t.content.children);
        var after = r;
        nodes.forEach(function (n) { after.after(n); after = n; window.htmx.process(n); });
        r.setAttribute("aria-expanded", "true");
        savePrefs({ expand: r.dataset.id });
      })
      .catch(function () { status(f.dataset.msgError); })
      .then(function () { r.removeAttribute("aria-busy"); });
  }
  function parentRow(f, r) {
    var p = r.dataset.parent;
    return p ? f.querySelector('.fr-folder[data-id="' + p + '"]') : null;
  }

  // ---- mouse -----------------------------------------------------------------------------------
  // Shift/Ctrl/Cmd clicks select rows, not text (instead of user-select:none, which is costly to
  // scroll in WebKit with thousands of rows)
  document.addEventListener("mousedown", function (e) {
    if ((e.shiftKey || e.metaKey || e.ctrlKey) && e.target.closest("#finder .fr")) e.preventDefault();
  });
  document.addEventListener("click", function (e) {
    var f = finder();
    if (!f) return;
    var sortBtn = e.target.closest("#finder [data-sort]");
    if (sortBtn) { sortBy(f, sortBtn.dataset.sort); return; }
    var viewBtn = e.target.closest("[data-view]");
    if (viewBtn && viewBtn.closest(".finder-bar")) { setView(viewBtn.dataset.view); return; }
    var r = e.target.closest("#finder .fr");
    if (!r) {
      if (!e.target.closest("#finder-menu")) closeMenu();
      return;
    }
    if (e.target.closest("[data-twisty]")) {
      e.preventDefault();
      if (r.getAttribute("aria-expanded") === "true") collapse(f, r); else expand(f, r);
      focusRow(f, r, true);
      return;
    }
    if (e.target.closest("[data-menu]")) {
      e.preventDefault();
      if (r.getAttribute("aria-selected") !== "true") selectOnly(f, r);
      focusRow(f, r, true);
      var b = e.target.closest("[data-menu]").getBoundingClientRect();
      openMenu(f, b.right, b.bottom, e.target.closest("[data-menu]"));
      return;
    }
    var link = e.target.closest("a[href]");
    if (e.shiftKey || e.metaKey || e.ctrlKey) {
      e.preventDefault(); // a modifier selects, never opens a new tab from the list
      if (e.shiftKey) selectRange(f, r); else toggle(f, r);
      focusRow(f, r, true);
      return;
    }
    if (link) return; // the name opens (boosted navigation)
    if (narrow.matches && !isColumns(f)) { open(r); return; } // phones: a tap opens, "…" has the rest
    selectOnly(f, r);
    focusRow(f, r, true);
  });
  document.addEventListener("dblclick", function (e) {
    var r = e.target.closest("#finder .fr");
    if (!r || e.target.closest("[data-twisty], [data-menu], a")) return;
    open(r);
  });
  document.addEventListener("contextmenu", function (e) {
    var f = finder(), r = e.target.closest("#finder .fr");
    if (!f || !r) return;
    e.preventDefault();
    if (r.getAttribute("aria-selected") !== "true") selectOnly(f, r);
    focusRow(f, r, true);
    openMenu(f, e.clientX, e.clientY, null);
  });

  // ---- keyboard --------------------------------------------------------------------------------
  function columns(f, all) {
    if (isList(f) || isGallery(f) || isColumns(f) || all.length < 2) return 1; // the gallery strip is one row
    var top = all[0].offsetTop, n = 0;
    while (n < all.length && all[n].offsetTop === top) n++;
    return Math.max(1, n);
  }
  document.addEventListener("keydown", function (e) {
    var f = finder();
    if (!f || !f.contains(e.target) || e.target.closest("input, select, textarea") || e.target.isContentEditable) return;
    // 1–4 switch the view (the toolbar's data-key); plain digits only, never with a modifier
    if (/^[1-4]$/.test(e.key) && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey) {
      var vb = document.querySelector('.finder-bar [data-view][data-key="' + e.key + '"]');
      if (vb) { e.preventDefault(); if (vb.getAttribute("aria-pressed") !== "true") setView(vb.dataset.view, true); }
      return;
    }
    var all = rowsOf(f), r = e.target.closest(".fr") || current(f);
    if (!r) return;
    var i = all.indexOf(r), step = columns(f, all), next = null;
    var mod = e.metaKey || e.ctrlKey;
    switch (e.key) {
      case "ArrowDown": next = all[Math.min(all.length - 1, i + step)]; break;
      case "ArrowUp": next = all[Math.max(0, i - step)]; break;
      case "Home": next = all[0]; break;
      case "End": next = all[all.length - 1]; break;
      case "ArrowRight":
        if (isColumns(f)) { e.preventDefault(); colInto(f, r); return; }
        if (!isList(f)) { next = all[Math.min(all.length - 1, i + 1)]; break; }
        e.preventDefault();
        if (r.getAttribute("aria-expanded") === "false") expand(f, r);
        else if (r.getAttribute("aria-expanded") === "true" && all[i + 1] && level(all[i + 1]) > level(r)) { selectOnly(f, all[i + 1]); focusRow(f, all[i + 1]); }
        return;
      case "ArrowLeft":
        if (isColumns(f)) { e.preventDefault(); colBack(f); return; }
        if (!isList(f)) { next = all[Math.max(0, i - 1)]; break; }
        e.preventDefault();
        if (r.getAttribute("aria-expanded") === "true") collapse(f, r);
        else { var p = parentRow(f, r); if (p) { selectOnly(f, p); focusRow(f, p); } }
        return;
      case "Enter": e.preventDefault(); open(r); return;
      case " ":
        e.preventDefault();
        if (e.target.closest("[data-twisty], [data-menu]")) return;
        if (isGallery(f)) { galToggle(); return; }
        if (r.dataset.kind === "video") quickLook(r);
        else if (isList(f)) { if (r.getAttribute("aria-expanded") === "true") collapse(f, r); else expand(f, r); }
        return;
      case "Delete": case "Backspace":
        if (!canEdit(f)) return;
        e.preventDefault();
        if (r.getAttribute("aria-selected") !== "true") selectOnly(f, r);
        act("delete");
        return;
      case "F2":
        if (!canEdit(f)) return;
        e.preventDefault(); selectOnly(f, r); act("rename"); return;
      case "ContextMenu": case "F10":
        if (e.key === "F10" && !e.shiftKey) return;
        e.preventDefault();
        if (r.getAttribute("aria-selected") !== "true") selectOnly(f, r);
        var b = r.getBoundingClientRect();
        openMenu(f, b.left + 32, b.bottom, null);
        return;
      case "a": case "A":
        if (!mod) return;
        e.preventDefault();
        all.forEach(function (x) { setSel(x, true); });
        announce(f);
        return;
      case "Escape":
        all.forEach(function (x) { setSel(x, false); });
        announce(f);
        return;
      default: return;
    }
    if (!next) return;
    e.preventDefault();
    if (e.shiftKey) selectRange(f, next);
    else if (!mod) selectOnly(f, next);
    focusRow(f, next);
  });

  // ---- sort and view (remembered per user) -----------------------------------------------------
  function sortBy(f, col) {
    var th = f.querySelector('[aria-sort] [data-sort="' + col + '"]');
    var dir = "asc";
    if (th) dir = th.closest("[aria-sort]").getAttribute("aria-sort") === "ascending" ? "desc" : "asc";
    else if (col === "modified" || col === "size" || col === "duration") dir = "desc";
    savePrefs({ sort: col, sort_dir: dir }).then(function (res) {
      if (!res.ok) { status(f.dataset.msgError); return; }
      reloadResults().then(function () {
        var b = document.querySelector('#finder [data-sort="' + col + '"]');
        if (b) b.focus();
      });
    });
  }
  // setView: refocus — from the keyboard, focus goes back into the new view, on the same item if
  // it is still shown (a child of an expanded folder is not, outside the list), else the first.
  function setView(view, refocus) {
    var f = finder(), was = f && current(f), id = was ? was.dataset.id : "";
    savePrefs({ view: view }).then(function (res) {
      if (!res.ok) return;
      document.querySelectorAll(".finder-bar [data-view]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.dataset.view === view)); });
      reloadResults().then(function () {
        var nf = finder();
        if (!refocus || !nf) return;
        var r = (id && nf.querySelector('.fr[data-id="' + id + '"]')) || rowsOf(nf)[0];
        if (!r) return;
        selectOnly(nf, r);
        focusRow(nf, r);
      });
    });
  }

  // ---- menu ------------------------------------------------------------------------------------
  var menuReturn = null;
  function menu() { return document.getElementById("finder-menu"); }
  function openMenu(f, x, y, returnTo) {
    var m = menu();
    if (!m) return;
    var sel = selected(f);
    if (!sel.length) return;
    var kinds = {};
    sel.forEach(function (r) { kinds[r.dataset.kind] = true; });
    var anyDeleted = sel.some(function (r) { return r.classList.contains("deleted"); });
    Array.prototype.forEach.call(m.querySelectorAll("[data-act]"), function (b) {
      var only = b.dataset.only, show = true;
      if (only && (Object.keys(kinds).length !== 1 || !kinds[only])) show = false;
      if (b.hasAttribute("data-single") && sel.length !== 1) show = false;
      if (b.dataset.act === "open" && sel.length !== 1) show = false;
      if (b.dataset.act === "embed" && sel[0].dataset.status !== "ready") show = false;
      if (b.dataset.act === "quicklook" && isGallery(f)) show = false; // the stage already shows it
      if ((b.dataset.act === "move" || b.dataset.act === "rename") && anyDeleted) show = false;
      b.hidden = !show;
    });
    var items = m.querySelectorAll("[data-act]:not([hidden])");
    if (!items.length) return;
    menuReturn = returnTo || sel[0];
    m.hidden = false;
    var w = m.offsetWidth, h = m.offsetHeight;
    m.style.left = Math.max(8, Math.min(x - w, window.innerWidth - w - 8)) + "px";
    m.style.top = Math.max(8, Math.min(y + 4, window.innerHeight - h - 8)) + "px";
    if (x - w < 8) m.style.left = Math.min(x, window.innerWidth - w - 8) + "px";
    items[0].focus();
  }
  function closeMenu(refocus) {
    var m = menu();
    if (!m || m.hidden) return;
    m.hidden = true;
    if (refocus && menuReturn) menuReturn.focus();
    menuReturn = null;
  }
  document.addEventListener("keydown", function (e) {
    var m = menu();
    if (!m || m.hidden || !m.contains(e.target)) return;
    var items = Array.prototype.slice.call(m.querySelectorAll("[data-act]:not([hidden])"));
    var i = items.indexOf(document.activeElement);
    if (e.key === "ArrowDown") { e.preventDefault(); items[(i + 1) % items.length].focus(); }
    else if (e.key === "ArrowUp") { e.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
    else if (e.key === "Home") { e.preventDefault(); items[0].focus(); }
    else if (e.key === "End") { e.preventDefault(); items[items.length - 1].focus(); }
    else if (e.key === "Escape") { e.preventDefault(); closeMenu(true); }
    else if (e.key === "Tab") { closeMenu(false); }
  });
  document.addEventListener("click", function (e) {
    var b = e.target.closest("#finder-menu [data-act]");
    if (!b) return;
    closeMenu(true);
    act(b.dataset.act);
  });
  window.addEventListener("resize", function () { closeMenu(false); });
  document.addEventListener("scroll", function () { closeMenu(false); }, true);
  document.addEventListener("htmx:beforeSwap", function () { closeMenu(false); });

  // ---- actions ---------------------------------------------------------------------------------
  function ids(sel) {
    return {
      video_ids: sel.filter(function (r) { return r.dataset.kind === "video"; }).map(function (r) { return r.dataset.id; }),
      folder_ids: sel.filter(function (r) { return r.dataset.kind === "folder"; }).map(function (r) { return r.dataset.id; })
    };
  }
  function act(name) {
    var f = finder();
    if (!f) return;
    var sel = selected(f);
    if (!sel.length) return;
    var r = sel[0];
    switch (name) {
      case "open": open(r); break;
      case "quicklook": quickLook(r); break;
      case "rename": rename(f, r); break;
      case "move": moveDialog(f, sel); break;
      case "embed": copyEmbed(f, r); break;
      case "upload": pickUpload(f, r.dataset.tenant, r.dataset.id, r.dataset.name); break;
      case "delete": remove(f, sel); break;
    }
  }

  function dialogResult(d) {
    return new Promise(function (resolve) {
      d.returnValue = "";
      d.addEventListener("close", function h() { d.removeEventListener("close", h); resolve(d.returnValue); });
      d.showModal();
    });
  }

  // Enter in a dialog's text field means OK (the form's first button, its default, is Cancel)
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Enter" || e.isComposing || !e.target.matches(".fdialog input[type=text], .fdialog input:not([type])")) return;
    e.preventDefault();
    var d = e.target.closest("dialog");
    if (e.target.checkValidity()) d.close("ok");
    else e.target.reportValidity();
  });

  function remove(f, sel) {
    var d = document.getElementById("finder-confirm");
    if (!d) return;
    d.querySelector("[data-text]").textContent = fmt(f.dataset.msgDeleteConfirm, { n: sel.length });
    var back = sel[0];
    dialogResult(d).then(function (v) {
      if (v !== "ok") { back.focus(); return; }
      postJSON("/admin/items/delete", ids(sel)).then(function (res) {
        if (!res.ok) { status((res.body && res.body.error) || f.dataset.msgError); return; }
        var all = rowsOf(f), after = all[all.indexOf(sel[sel.length - 1]) + 1];
        sel.forEach(function (r) { descendants(r).forEach(function (x) { x.remove(); }); r.remove(); });
        status(fmt(f.dataset.msgDeleted, { n: sel.length }));
        var rest = rowsOf(f);
        var next = after && after.isConnected ? after : rest[rest.length - 1];
        if (next) { selectOnly(f, next); focusRow(f, next); } else reloadResults();
      }).catch(function () { status(f.dataset.msgError); });
    });
  }

  function rename(f, r) {
    var d = document.getElementById("finder-rename");
    if (!d) return;
    var input = d.querySelector("input"), err = d.querySelector("[data-error]");
    input.value = r.dataset.name || "";
    err.hidden = true;
    var once = function () {
      dialogResult(d).then(function (v) {
        if (v !== "ok") { r.focus(); return; }
        var name = input.value.trim();
        if (!name || name === r.dataset.name) { r.focus(); return; }
        var url = r.dataset.kind === "folder" ? "/admin/folders/" + r.dataset.id + "/rename" : "/admin/videos/" + r.dataset.id + "/rename";
        postForm(url, { name: name }).then(function (res) {
          if (!res.ok) { err.textContent = (res.body && res.body.error) || f.dataset.msgError; err.hidden = false; once(); return; }
          var newName = res.body.name || res.body.title || name;
          r.dataset.name = newName;
          var a = r.querySelector(".fr-link, .fcard-name");
          if (a) a.textContent = newName;
          status(f.dataset.msgRenamed);
          r.focus();
        }).catch(function () { err.textContent = f.dataset.msgError; err.hidden = false; once(); });
      });
      setTimeout(function () { input.select(); }, 0);
    };
    once();
  }

  function moveDialog(f, sel) {
    var d = document.getElementById("finder-move");
    if (!d) return;
    var s = d.querySelector("select"), err = d.querySelector("[data-error]");
    err.hidden = true;
    // a folder cannot go into itself or below itself
    var blocked = sel.filter(function (r) { return r.dataset.kind === "folder"; }).map(function (r) {
      var o = s.querySelector('option[value="' + r.dataset.id + '"]');
      return o ? o.textContent : null;
    }).filter(Boolean);
    Array.prototype.forEach.call(s.options, function (o) {
      o.disabled = !!o.value && blocked.some(function (p) { return o.textContent === p || o.textContent.indexOf(p + " / ") === 0; });
    });
    s.value = sel[0].dataset.parent || f.dataset.folder || "";
    if (s.selectedOptions[0] && s.selectedOptions[0].disabled) s.value = "";
    dialogResult(d).then(function (v) {
      if (v !== "ok") { sel[0].focus(); return; }
      move(f, sel, s.value);
    });
  }
  function move(f, sel, target) {
    var body = ids(sel);
    body.target = target;
    body.tenant_id = f.dataset.tenant;
    return postJSON("/admin/items/move", body).then(function (res) {
      if (!res.ok) {
        var e = res.body && (res.body.error || (res.body.errors && res.body.errors[0] && res.body.errors[0].error));
        status(e || f.dataset.msgError);
        if (res.status === 409 && res.body && res.body.moved) reloadResults();
        return;
      }
      status(fmt(f.dataset.msgMoved, { n: res.body.moved }));
      reloadResults().then(function () { status(fmt(f.dataset.msgMoved, { n: res.body.moved })); });
    }).catch(function () { status(f.dataset.msgError); });
  }

  function copyEmbed(f, r) {
    if (!window.adminCopyLater) return;
    var req = postForm("/admin/videos/" + r.dataset.id + "/test-link", { kind: "embed", ttl: "3600" }).then(function (res) {
      if (!res.ok || !res.body.url) throw new Error(res.body.error || f.dataset.msgError);
      return res.body.url;
    });
    window.adminCopyLater(req).then(function () { status(f.dataset.msgCopied); }, function (e) { status(e && e.message || f.dataset.msgError); });
  }

  // ---- uploads into a folder (menu "upload here" and files dropped from the OS) ------------------
  function queue(f, tenant, folderId, folderName, entries) {
    if (!window.uploadManager || !entries.length || !tenant) return;
    window.uploadManager.add(entries, { tenant: tenant, base: folderId || "" });
    status(fmt(f.dataset.msgQueued, { n: entries.length, folder: folderName || "" }));
  }
  function pickUpload(f, tenant, folderId, folderName) {
    var input = document.createElement("input");
    input.type = "file";
    input.multiple = true;
    input.accept = "video/*,audio/*,.srt,.vtt,.mkv,.mov,.mp4,.m4a,.mp3,.aac,.wav";
    input.addEventListener("change", function () {
      queue(f, tenant, folderId, folderName, Array.prototype.map.call(input.files, function (file) { return { file: file, path: file.name }; }));
    });
    input.click();
  }

  // ---- drag and drop ---------------------------------------------------------------------------
  var dragging = null; // the rows being moved
  function clearDrop() { document.querySelectorAll(".drop-target").forEach(function (x) { x.classList.remove("drop-target"); }); }
  document.addEventListener("dragstart", function (e) {
    var f = finder(), r = e.target.closest && e.target.closest("#finder .fr[draggable=true]");
    if (!f || !r || !canEdit(f)) return;
    // columns: dragging an item that is not selected moves just it and leaves the selection (and
    // with it the columns to the right, where it may be dropped) as it is
    var unselected = r.getAttribute("aria-selected") !== "true";
    if (unselected && !isColumns(f)) selectOnly(f, r);
    dragging = (unselected && isColumns(f) ? [r] : selected(f)).filter(function (x) { return x.getAttribute("draggable") === "true"; });
    if (!dragging.length) { dragging = null; e.preventDefault(); return; }
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", dragging.map(function (x) { return x.dataset.name; }).join("\n"));
    dragging.forEach(function (x) { x.classList.add("dragging"); });
  });
  document.addEventListener("dragend", function () {
    if (dragging) dragging.forEach(function (x) { x.classList.remove("dragging"); });
    dragging = null;
    clearDrop();
  });
  // dropTarget: the folder under the pointer; null when a drop there is not allowed.
  function dropTarget(f, e) {
    var t = e.target.closest && e.target.closest("[data-drop-folder]");
    if (!t && e.target.closest && e.target.closest("#finder") && f.dataset.browsing === "true" && f.dataset.tenant) t = f; // the list itself: its folder
    if (!t) return null;
    var id = t === f ? f.dataset.folder : t.dataset.dropFolder;
    var tenant = t === f ? f.dataset.tenant : t.dataset.tenant;
    if (dragging) {
      if (t === f || tenant !== f.dataset.tenant) return null;
      for (var i = 0; i < dragging.length; i++) {
        var d = dragging[i];
        if (d.dataset.kind === "folder" && d.dataset.id === id) return null; // into itself
        if ((d.dataset.parent || f.dataset.folder || "") === id) return null; // already there
      }
      if (isColumns(f)) { // a column right of a dragged folder shows what is inside it
        var cols = colList(), ti = cols.indexOf(t.closest(".fcol"));
        for (var c = 0; c < ti; c++) {
          var ps = cols[c].querySelectorAll('.fr[aria-selected="true"]');
          if (ps.length === 1 && dragging.some(function (d) { return d.dataset.kind === "folder" && d.dataset.id === ps[0].dataset.id; })) return null;
        }
      }
      if (t.classList.contains("fr")) { // below a dragged folder?
        for (var p = t; p; p = parentRow(f, p)) {
          if (dragging.some(function (d) { return d.dataset.kind === "folder" && d.dataset.id === p.dataset.id && p !== t; })) return null;
        }
      }
      return { el: t, id: id, tenant: tenant };
    }
    if (window.uploadDrop && window.uploadDrop.hasFiles(e.dataTransfer) && f.dataset.canUpload === "true") {
      return { el: t, id: id, tenant: tenant, files: true };
    }
    return null;
  }
  document.addEventListener("dragover", function (e) {
    var f = finder();
    if (!f) return;
    var t = dropTarget(f, e);
    clearDrop();
    if (!t) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = t.files ? "copy" : "move";
    t.el.classList.add("drop-target");
  });
  document.addEventListener("dragleave", function (e) {
    if (!e.relatedTarget || !document.documentElement.contains(e.relatedTarget)) clearDrop();
  });
  document.addEventListener("drop", function (e) {
    var f = finder();
    if (!f) return;
    var t = dropTarget(f, e);
    clearDrop();
    if (!t) return;
    e.preventDefault();
    if (t.files) {
      var name = t.el === f ? f.dataset.folderName : (t.el.dataset.name || t.el.textContent.trim());
      window.uploadDrop.entries(e.dataTransfer).then(function (entries) { queue(f, t.tenant, t.id, name, entries); });
      return;
    }
    var rows = dragging;
    dragging = null;
    if (rows && rows.length) move(f, rows, t.id);
  });

  // ---- grid card size (S/M/L/XL, remembered) ----------------------------------------------------
  var sizeSave = null;
  document.addEventListener("input", function (e) {
    var el = e.target.closest && e.target.closest("[data-grid-size]"), f = finder();
    if (!el || !f) return;
    var size = el.dataset.sizes.split(" ")[el.value] || "m";
    f.dataset.size = size;
    el.setAttribute("aria-valuetext", (el.dataset.labels.split("|")[el.value]) || size);
    clearTimeout(sizeSave);
    sizeSave = setTimeout(function () { savePrefs({ grid_size: size }); }, 400);
  });

  // ---- gallery stage: the selected video's player and details (or the folder's mosaic) ---------
  var galTimer = null, galShown = "";
  function galShow(f, r) {
    var stage = document.getElementById("gal-stage");
    if (!stage || !r || galShown === r.dataset.id) return;
    galShown = r.dataset.id;
    clearTimeout(galTimer);
    galTimer = setTimeout(function () { // arrows held down: only the last one loads
      stage = document.getElementById("gal-stage");
      if (!stage || !r.isConnected) return; // the view changed meanwhile
      if (window.adminStopPlayer) window.adminStopPlayer();
      if (r.dataset.kind === "video") {
        window.htmx.ajax("GET", "/admin/videos/" + r.dataset.id + "/quicklook?panel=gallery", { target: "#gal-stage", swap: "innerHTML" });
        return;
      }
      galFolder(f, stage, r);
    }, 120);
  }
  // galFolder builds the stage of a folder from its card (DOM APIs: names never become HTML).
  function galFolder(f, stage, r) {
    var view = document.createElement("div"), still = document.createElement("div");
    view.className = "gal-view"; still.className = "gal-still";
    var thumb = r.querySelector(".fcard-thumb");
    if (thumb) { var t = thumb.cloneNode(true); t.querySelectorAll("img").forEach(function (i) { i.loading = "eager"; }); still.appendChild(t); }
    view.appendChild(still);
    var info = document.createElement("aside"), h = document.createElement("h2"), meta = document.createElement("p");
    info.className = "gal-info"; info.setAttribute("aria-live", "polite");
    h.className = "gal-title"; h.textContent = r.dataset.name || "";
    meta.className = "muted"; meta.textContent = (r.querySelector(".fcard-meta") || {}).textContent || "";
    var actions = document.createElement("p"), a = document.createElement("a"), more = document.createElement("button");
    actions.className = "gal-actions";
    a.className = "btn btn-primary"; a.href = r.dataset.href; a.textContent = f.dataset.msgOpenFolder || "";
    more.type = "button"; more.className = "btn icon-only"; more.setAttribute("data-item-menu", "");
    more.setAttribute("aria-label", f.dataset.msgMore || ""); more.title = f.dataset.msgMore || "";
    var dots = r.querySelector(".fr-more svg");
    if (dots) more.appendChild(dots.cloneNode(true));
    actions.appendChild(a); actions.appendChild(more);
    info.appendChild(h); info.appendChild(meta); info.appendChild(actions);
    stage.replaceChildren(view, info);
    window.htmx.process(stage); // the link is boosted like every other
  }
  function galToggle() {
    var v = document.querySelector("#gal-stage video");
    if (!v) return;
    if (v.paused) { var p = v.play(); if (p && p.catch) p.catch(function () { /* blocked or not loaded yet */ }); } else v.pause();
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest("#gal-stage [data-item-menu], .fcol-pv [data-item-menu]"), f = finder();
    if (!b || !f) return;
    var r = selected(f)[0];
    if (!r) return;
    var box = b.getBoundingClientRect();
    openMenu(f, box.right, box.bottom, b);
  });
  document.addEventListener("htmx:beforeSwap", function (e) {
    // the list (view, filters, sort) or the stage is replaced: stop a playing stage first
    var t = e.detail.target;
    if (t && (t.id === "results" || t.id === "gal-stage") && document.querySelector("#gal-stage #player") && window.adminStopPlayer) window.adminStopPlayer();
    if (t && t.id === "results") { galShown = ""; clearTimeout(galTimer); }
  });

  // ---- columns: every folder level opens in a column to the right, a video in a preview ----------
  // Each column is a listbox; the one being worked in carries id="finder", so selection, keyboard,
  // menu, move, delete and drops act on that column. The other columns keep their selection: the
  // path. The path is remembered for the tab (sessionStorage) and opened again after a reload.
  var colTimer = null;
  function colsRoot() { return document.querySelector(".fcols"); }
  function colList() { var c = colsRoot(); return c ? Array.prototype.slice.call(c.querySelectorAll(".fcol")) : []; }
  function colActivate(col) {
    var f = finder();
    if (!col || col === f) return;
    if (f) f.removeAttribute("id");
    col.id = "finder";
  }
  function colTrim(col) { // drop every column (and the preview) right of col
    while (col.nextElementSibling) col.nextElementSibling.remove();
  }
  function colKey() {
    var c = colList()[0];
    return c ? "fcols:" + (c.dataset.tenant || "") + ":" + (c.dataset.folder || "") : "";
  }
  function colSavePath() {
    var ids = [];
    colList().some(function (c) {
      var s = c.querySelectorAll('.fr[aria-selected="true"]');
      if (s.length !== 1) return true;
      ids.push(s[0].dataset.id);
      return false;
    });
    try { sessionStorage.setItem(colKey(), JSON.stringify(ids.slice(0, 32))); } catch (e) { /* private mode */ }
  }
  // colSync: the selection of column f changed. One item: show what is in it (debounced, arrows
  // held down load only the last); none or several: nothing right of the column.
  function colSync(f) {
    var sel = selected(f), one = sel.length === 1 ? sel[0] : null, id = one ? one.dataset.id : "";
    if (f.dataset.shows === id && (!id || f.nextElementSibling)) { colSavePath(); return; }
    f.dataset.shows = id;
    clearTimeout(colTimer);
    colTrim(f);
    colSavePath();
    if (one) colTimer = setTimeout(function () { if (f.isConnected && f.dataset.shows === id) colOpen(f, one); }, 120);
  }
  // colOpen fills the column right of f for row r: a folder's contents or a video's preview.
  function colOpen(f, r) {
    clearTimeout(colTimer);
    colTrim(f);
    var video = r.dataset.kind === "video";
    var url = video ? "/admin/videos/" + encodeURIComponent(r.dataset.id) + "/quicklook?panel=column"
      : "/admin/videos/rows?" + new URLSearchParams({ folder: r.dataset.id, level: "1" }).toString();
    var el = document.createElement(video ? "aside" : "ul");
    if (video) {
      el.className = "fcol-pv";
      el.setAttribute("aria-label", r.dataset.name || "");
    } else {
      Array.prototype.forEach.call(colList()[0].attributes, function (a) {
        if (a.name !== "id" && a.name !== "data-shows" && a.name !== "data-watched") el.setAttribute(a.name, a.value);
      });
      el.dataset.folder = r.dataset.id;
      el.dataset.dropFolder = r.dataset.id;
      el.dataset.folderName = r.dataset.name || "";
      el.setAttribute("aria-label", r.dataset.name || "");
      el.setAttribute("aria-busy", "true");
    }
    f.after(el);
    if (!video) colWatch(el);
    return fetch(url, { credentials: "same-origin", headers: { "HX-Request": "true" } })
      .then(function (res) {
        if (res.redirected || !res.ok) throw new Error(String(res.status));
        return res.text();
      })
      .then(function (html) {
        if (!el.isConnected) return null; // the selection moved on meanwhile
        el.innerHTML = html; // server-rendered, escaped by html/template
        el.removeAttribute("aria-busy");
        if (!video) {
          var first = el.querySelector(".fr");
          if (first) first.tabIndex = 0;
          else {
            var li = document.createElement("li");
            li.className = "fcol-empty muted small"; li.textContent = el.dataset.msgEmpty || "";
            el.appendChild(li);
          }
        }
        window.htmx.process(el);
        var c = colsRoot();
        if (c) c.scrollTo({ left: c.scrollWidth, behavior: "auto" });
        return el;
      })
      .catch(function () { el.remove(); status(f.dataset.msgError); return null; });
  }
  // colInto (Right): into the selected folder's column, on its first item.
  function colInto(f, r) {
    if (r.dataset.kind !== "folder") return;
    if (r.getAttribute("aria-selected") !== "true" || selected(f).length !== 1) selectOnly(f, r);
    var next = f.nextElementSibling;
    var ready = next && next.classList.contains("fcol") && next.dataset.folder === r.dataset.id && !next.hasAttribute("aria-busy")
      ? Promise.resolve(next) : colOpen(f, r);
    ready.then(function (col) {
      var first = col && col.querySelector(".fr");
      if (!first) return;
      colActivate(col);
      selectOnly(col, first);
      focusRow(col, first);
    });
  }
  // colBack (Left): to the parent column's item; this column stays (it shows that item).
  function colBack(f) {
    var prev = f.previousElementSibling;
    if (!prev || !prev.classList.contains("fcol")) return;
    clearTimeout(colTimer);
    rowsOf(f).forEach(function (x) { setSel(x, false); });
    f.dataset.shows = "";
    colTrim(f);
    var p = prev.querySelector('.fr[aria-selected="true"]') || current(prev);
    colActivate(prev);
    prev.dataset.shows = p ? p.dataset.id : "";
    colSavePath();
    if (p) focusRow(prev, p);
  }
  // colRestore opens the remembered path again (after a reload, a move, the back button).
  function colRestore(root) {
    var ids = [];
    try { ids = JSON.parse(sessionStorage.getItem(colKey()) || "[]"); } catch (e) { ids = []; }
    if (!Array.isArray(ids)) return;
    (function step(col, i) {
      if (!col || i >= ids.length || typeof ids[i] !== "string") return;
      var r = col.querySelector('.fr[data-id="' + CSS.escape(ids[i]) + '"]');
      if (!r) return;
      rowsOf(col).forEach(function (x) { setSel(x, x === r); x.tabIndex = x === r ? 0 : -1; });
      col.dataset.shows = r.dataset.id;
      colActivate(col);
      colOpen(col, r).then(function (next) { if (next && next.classList.contains("fcol")) step(next, i + 1); });
    })(root, 0);
  }
  // pointer or focus in another column: it becomes the one being worked in
  document.addEventListener("pointerdown", function (e) {
    var col = e.target.closest && e.target.closest(".fcol");
    if (col) colActivate(col);
  }, true);
  document.addEventListener("focusin", function (e) {
    var col = e.target.closest && e.target.closest(".fcol");
    if (col) colActivate(col);
  });
  document.addEventListener("click", function (e) {
    var b = e.target.closest(".fcol-pv [data-col-ql]"), f = finder();
    if (b && f) quickLook(selected(f)[0]);
  });
  document.addEventListener("htmx:beforeSwap", function (e) {
    if (e.detail.target && e.detail.target.id === "results") clearTimeout(colTimer);
  });

  // ---- hover scrub: a card's frames follow the pointer across its poster (grid, gallery strip) --
  // The frame sheet (10 per row, 16:9 tiles) loads on the first hover; until it is there the
  // poster shows through. Mouse and pen only: a touch has no hover.
  var scrubbing = null;
  function scrubOff() {
    if (scrubbing) { var el = scrubbing.querySelector(".fcard-scrub"); if (el) el.remove(); scrubbing = null; }
  }
  document.addEventListener("pointermove", function (e) {
    if (e.pointerType !== "mouse" && e.pointerType !== "pen") return;
    var th = e.target.closest && e.target.closest(".fcard-thumb[data-sprite]");
    if (th !== scrubbing) scrubOff();
    if (!th) return;
    var n = parseInt(th.dataset.spriteN, 10);
    if (!(n > 0 && n <= 100)) return;
    var box = th.getBoundingClientRect();
    var frac = Math.min(0.9999, Math.max(0, (e.clientX - box.left) / box.width));
    var i = Math.floor(frac * n), cols = Math.min(n, 10), rows = Math.ceil(n / cols);
    var el = th.querySelector(".fcard-scrub"), bar;
    if (!el) {
      el = document.createElement("span");
      el.className = "fcard-scrub";
      el.setAttribute("aria-hidden", "true");
      bar = document.createElement("span");
      bar.className = "fcard-scrub-bar";
      el.appendChild(bar);
      el.style.backgroundImage = 'url("' + th.dataset.sprite.replace(/["\\\n]/g, "") + '")';
      el.style.backgroundSize = (cols * 100) + "% " + (rows * 100) + "%";
      th.appendChild(el);
    } else bar = el.firstChild;
    el.style.backgroundPosition = (cols > 1 ? (i % cols) / (cols - 1) * 100 : 0) + "% " + (rows > 1 ? Math.floor(i / cols) / (rows - 1) * 100 : 0) + "%";
    bar.style.width = (frac * 100).toFixed(1) + "%";
    scrubbing = th;
  });
  document.addEventListener("pointerleave", scrubOff);

  // ---- scrolling: no hover effects until the scroll settles (.scroll-shield in admin.css) -------
  // A shield comes down only when a frame shows no scroll for 150 ms. The check runs in a frame,
  // after that frame's scroll events: a plain timer can fire between two slow frames (software
  // painting in WebKit) and hiding the shield there puts the cards under the pointer back into
  // hover, which makes the next frame slower still: a loop that held WebKit at ~300 ms per frame.
  function shieldIdle(s) { // s: {el, last, timer}; call on every scroll event
    s.last = performance.now();
    if (s.timer) return;
    s.el.hidden = false;
    s.timer = setTimeout(function check() {
      requestAnimationFrame(function () {
        if (performance.now() - s.last < 150) { s.timer = setTimeout(check, 150); return; }
        s.timer = null;
        s.el.hidden = true;
      });
    }, 150);
  }
  var win = { el: null, last: 0, timer: null };
  window.addEventListener("scroll", function () {
    if (!win.timer) {
      var res = document.getElementById("results");
      if (!res || !finder()) return; // only the Videos page has thousands of hoverable items
      if (!win.el || win.el.parentNode !== res) {
        win.el = document.createElement("div");
        win.el.className = "scroll-shield";
        win.el.setAttribute("aria-hidden", "true");
        res.appendChild(win.el);
      }
      scrubOff();
    }
    shieldIdle(win);
  }, { passive: true });

  // a column scrolls: its own shield (a listener on the column itself; scroll does not bubble)
  function colShield() {
    var col = this, sh = col.firstElementChild;
    if (!sh || !sh.classList.contains("fcol-shield")) {
      sh = document.createElement("li");
      sh.className = "fcol-shield";
      sh.setAttribute("role", "presentation");
      sh.setAttribute("aria-hidden", "true");
      col.prepend(sh);
    }
    shieldIdle(sh.idle || (sh.idle = { el: sh, last: 0, timer: null }));
  }
  function colWatch(col) {
    if (col && !col.dataset.watched) { col.dataset.watched = "1"; col.addEventListener("scroll", colShield, { passive: true }); }
  }

  // ---- density (list and columns), remembered; applied at once, no reload -------------------------
  document.addEventListener("click", function (e) {
    var b = e.target.closest(".finder-bar [data-density]");
    if (!b) return;
    var compact = b.getAttribute("aria-pressed") !== "true";
    b.setAttribute("aria-pressed", String(compact));
    document.querySelectorAll("#results [data-density]:not(button)").forEach(function (x) { x.dataset.density = compact ? "compact" : "comfortable"; });
    savePrefs({ density: compact ? "compact" : "comfortable" });
  });

  // ---- quick look ------------------------------------------------------------------------------
  var qlReturn = null;
  function quickLook(r) {
    var d = document.getElementById("finder-ql"), f = finder();
    if (!d || !r || r.dataset.kind !== "video") return;
    qlReturn = r;
    d.querySelector(".ql-title").textContent = r.dataset.name || "";
    var body = document.getElementById("finder-ql-body");
    body.textContent = f ? f.dataset.msgLoading : "";
    if (!d.open) d.showModal();
    window.htmx.ajax("GET", "/admin/videos/" + r.dataset.id + "/quicklook", { target: "#finder-ql-body", swap: "innerHTML" });
  }
  function closeQL() {
    var d = document.getElementById("finder-ql");
    if (d && d.open) d.close();
  }
  document.addEventListener("close", function (e) {
    if (!e.target || e.target.id !== "finder-ql") return;
    if (window.adminStopPlayer) window.adminStopPlayer();
    var body = document.getElementById("finder-ql-body");
    if (body) body.textContent = "";
    if (qlReturn && qlReturn.isConnected) qlReturn.focus();
    qlReturn = null;
  }, true);
  document.addEventListener("click", function (e) {
    if (e.target.closest("[data-ql-close]")) { closeQL(); return; }
    if (e.target.id === "finder-ql") closeQL(); // the backdrop
  });
  document.addEventListener("keydown", function (e) {
    var d = document.getElementById("finder-ql");
    if (!d || !d.open || !d.contains(e.target)) return;
    if (e.key === " " && !e.target.closest("video, button, a, input")) { e.preventDefault(); closeQL(); }
    if ((e.key === "ArrowDown" || e.key === "ArrowUp") && !e.target.closest("video, input")) {
      // like Finder: move the preview to the next / previous video
      var f = finder();
      if (!f || !qlReturn) return;
      var vids = rowsOf(f).filter(function (x) { return x.dataset.kind === "video"; });
      var n = vids[vids.indexOf(qlReturn) + (e.key === "ArrowDown" ? 1 : -1)];
      if (!n) return;
      e.preventDefault();
      if (window.adminStopPlayer) window.adminStopPlayer();
      selectOnly(f, n);
      focusRow(f, n, true);
      quickLook(n);
    }
  });
  document.addEventListener("htmx:beforeSwap", function (e) {
    if (e.detail.target === document.body) closeQL();
  });
})();
