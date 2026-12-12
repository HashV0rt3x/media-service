/* Upload page (Phase 16): destination, drop zone and the queue list. The queue itself is the
 * global upload manager (uploader.js), so uploads keep running when the user leaves this page;
 * this script only adds files to it and shows its list. It runs whenever the page appears —
 * a full load or a boosted navigation (htmx.onLoad).
 */
(function () {
  "use strict";
  if (!window.htmx) return;

  function init(app) {
    var UM = window.uploadManager;
    if (!UM || app.dataset.ready) return;
    app.dataset.ready = "1";
    var M = app.dataset;
    var zone = document.getElementById("dropzone");
    var fileInput = document.getElementById("file-input");
    var dirInput = document.getElementById("dir-input");
    var folderSelect = document.getElementById("target-folder");
    var queueCard = document.getElementById("queue");
    var list = document.getElementById("queue-list");
    var summary = document.getElementById("queue-summary");
    var overall = document.getElementById("queue-overall");
    var overallStats = document.getElementById("queue-stats");
    var waitingNote = document.getElementById("waiting-note");
    var LANG_NAMES = {};
    try { LANG_NAMES = JSON.parse(M.langNames || "{}"); } catch (e) { /* no names */ }

    function fmt(tpl, vals) { return String(tpl || "").replace(/\{(\w+)\}/g, function (_, k) { return vals[k] !== undefined ? vals[k] : ""; }); }
    function tenant() { return app.dataset.tenant; }
    function baseFolder() { return folderSelect ? folderSelect.value : ""; }

    if (folderSelect) {
      folderSelect.addEventListener("change", function () {
        var opt = folderSelect.options[folderSelect.selectedIndex];
        var name = document.getElementById("dest-path").dataset.tenantName;
        document.getElementById("dest-text").textContent = folderSelect.value ? name + " / " + opt.textContent : name;
        var href = "/admin/videos?tenant=" + encodeURIComponent(tenant()) + (folderSelect.value ? "&folder=" + encodeURIComponent(folderSelect.value) : "");
        document.getElementById("dest-open").setAttribute("href", href);
      });
    }

    // Language of subtitles without a code in their name: the page's choice, remembered.
    var subLangSelect = document.getElementById("sub-lang");
    function subLang() { return (subLangSelect && subLangSelect.value) || "uz"; }
    if (subLangSelect) {
      var saved = null;
      try { saved = localStorage.getItem("admin-upload-sub-lang"); } catch (e) { /* private mode */ }
      var want = LANG_NAMES[saved] ? saved : (LANG_NAMES[document.documentElement.lang] ? document.documentElement.lang : "uz");
      Object.keys(LANG_NAMES).sort(function (a, b) { return LANG_NAMES[a].localeCompare(LANG_NAMES[b]); }).forEach(function (code) {
        var o = document.createElement("option"); o.value = code; o.textContent = LANG_NAMES[code] + " (" + code + ")";
        if (code === want) o.selected = true;
        subLangSelect.appendChild(o);
      });
      subLangSelect.addEventListener("change", function () {
        try { localStorage.setItem("admin-upload-sub-lang", subLangSelect.value); } catch (e) { /* private mode */ }
      });
    }

    function addEntries(entries) { UM.add(entries, { tenant: tenant(), base: baseFolder(), subLang: subLang() }); }
    function fromInput(input) {
      var out = Array.prototype.map.call(input.files, function (f) { return { file: f, path: f.webkitRelativePath || f.name }; });
      input.value = "";
      if (out.length) addEntries(out);
    }
    document.getElementById("pick-files").addEventListener("click", function (e) { e.stopPropagation(); fileInput.click(); });
    document.getElementById("pick-folder").addEventListener("click", function (e) { e.stopPropagation(); dirInput.click(); });
    fileInput.addEventListener("change", function () { fromInput(fileInput); });
    dirInput.addEventListener("change", function () { fromInput(dirInput); });
    zone.addEventListener("click", function (e) { if (e.target === zone || e.target.closest(".drop-main, .i3d")) fileInput.click(); });
    zone.addEventListener("keydown", function (e) {
      if ((e.key === "Enter" || e.key === " ") && e.target === zone) { e.preventDefault(); fileInput.click(); }
    });
    ["dragenter", "dragover"].forEach(function (ev) { zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.add("over"); }); });
    ["dragleave", "drop"].forEach(function (ev) { zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.remove("over"); }); });
    zone.addEventListener("drop", function (e) { window.uploadDrop.entries(e.dataTransfer).then(addEntries); });

    function humanBytes(n) {
      var u = ["B", "KiB", "MiB", "GiB", "TiB"], i = 0;
      while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
      return (i ? n.toFixed(1) : n) + " " + u[i];
    }

    UM.subscribe(function (s) {
      if (!document.body.contains(app)) return false; // the page was left: stop listening
      queueCard.hidden = s.total + s.skipped === 0;
      UM.renderList(list, { idPrefix: "q-" });
      summary.textContent = fmt(M.msgSummary, { done: s.done, total: s.total, skipped: s.skipped, failed: s.failed });
      overall.value = s.pct;
      overallStats.textContent = s.bytes && s.done < s.total ? fmt(M.msgProgress, { pct: s.pct, sent: humanBytes(s.sent), total: humanBytes(s.bytes) }) : "";
      waitingNote.hidden = s.waiting === 0;
      waitingNote.querySelector("span").textContent = fmt(M.msgWaitingNote, { n: s.waiting });
      app.dataset.state = JSON.stringify({ done: s.done, total: s.total, skipped: s.skipped, failed: s.failed, waiting: s.waiting, active: s.active });
      return true;
    });
  }

  // uploadDrop.entries reads a drop (files and whole folders) as [{file, path}]. Used by this page
  // and by the Finder list (drop files on a folder).
  function walk(entry, out) {
    if (entry.isFile) {
      return new Promise(function (resolve) {
        entry.file(function (f) { out.push({ file: f, path: entry.fullPath.replace(/^\//, "") }); resolve(); }, function () { resolve(); });
      });
    }
    if (!entry.isDirectory) return Promise.resolve();
    var reader = entry.createReader();
    return new Promise(function (resolve) {
      var all = [];
      (function next() {
        reader.readEntries(function (batch) {
          if (!batch.length) { Promise.all(all.map(function (e) { return walk(e, out); })).then(resolve); return; }
          all = all.concat(Array.prototype.slice.call(batch));
          next();
        }, function () { resolve(); });
      })();
    });
  }
  window.uploadDrop = {
    entries: function (dt) {
      var dirs = [], out = [];
      if (dt.items && dt.items.length && dt.items[0].webkitGetAsEntry) {
        // everything synchronously: the item list is only valid during the event. Top-level files
        // come from getAsFile(), not entry.file(): WebKit rejects entry.file() with NotFoundError
        // for a dropped file that has no path on disk, and the file would be lost.
        for (var i = 0; i < dt.items.length; i++) {
          if (dt.items[i].kind !== "file") continue;
          var en = dt.items[i].webkitGetAsEntry(), file = dt.items[i].getAsFile();
          if (en && en.isDirectory) dirs.push(en);
          else if (file) out.push({ file: file, path: file.name });
        }
      } else {
        out = Array.prototype.map.call(dt.files, function (f) { return { file: f, path: f.name }; });
      }
      return Promise.all(dirs.map(function (en) { return walk(en, out); })).then(function () { return out; });
    },
    hasFiles: function (dt) { return !!dt && Array.prototype.indexOf.call(dt.types || [], "Files") >= 0; }
  };

  window.htmx.onLoad(function (el) {
    var app = el.id === "upload-app" ? el : el.querySelector && el.querySelector("#upload-app");
    if (app) init(app);
  });
})();
