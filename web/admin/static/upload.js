/* Upload queue: files, multiple files and whole (nested) folders, resumable with tus-js-client.
 *
 * - Only video files are queued (extension + MIME); everything else is listed as skipped. The
 *   server checks every upload with ffprobe anyway.
 * - Folder structure is recreated below the chosen destination folder (POST /admin/upload/folders),
 *   titles are the file names without extension (the server derives them).
 * - At most MAX_PARALLEL uploads run at once; pause/resume all, retry failed, cancel one or all
 *   (cancelling deletes the video created for an unfinished upload).
 * - The queue is kept in localStorage. Browsers do not keep file handles across a reload, so after
 *   a reload unfinished items wait until the same files are chosen or dropped again; they are
 *   matched by path, size and modification time and continue from the server's offset (tus).
 * - A file whose name already exists in the target folder asks: skip, replace or keep both.
 * - Sidecar files are matched to a video of the same batch by name: "lesson1.uz.srt",
 *   "lesson1.ru.vtt" (subtitles) and "lesson1.ru.m4a" (extra audio language) belong to
 *   "lesson1.<video ext>" in the same folder. A subtitle without a language code ("lesson1.srt",
 *   "81. Intro.srt") takes the language chosen on the page. Matches show in the queue right away and are
 *   uploaded once their video exists on the server; unmatched ones are skipped with a reason.
 * No inline handlers or styles (strict CSP).
 */
(function () {
  "use strict";
  var app = document.getElementById("upload-app");
  if (!app || !window.tus) return;
  var M = app.dataset;
  var csrf = document.querySelector('meta[name="csrf-token"]').getAttribute("content");
  var STORE = "admin-upload-queue:v1";
  var MAX_PARALLEL = 3;
  var CHUNK = 8 * 1024 * 1024;
  var STATE_TTL = 23 * 3600 * 1000; // upload tokens live 24 h
  var VIDEO_EXT = ["mp4", "m4v", "mov", "mkv", "webm", "avi", "mpg", "mpeg", "ts", "mts", "m2ts", "3gp", "wmv", "flv", "ogv"];
  var OK_MIME = /^(video\/|application\/(x-matroska|mp4|vnd\.rn-realmedia|octet-stream)$)/;
  var SUB_EXT = ["srt", "vtt"];
  var AUD_EXT = ["m4a", "mp3", "aac", "wav", "ogg", "opus", "flac", "mka"];
  var LANG_ALIAS = {}, LANG_NAMES = {};
  try { LANG_ALIAS = JSON.parse(M.langAlias || "{}"); LANG_NAMES = JSON.parse(M.langNames || "{}"); } catch (e) { /* no matching */ }

  var zone = document.getElementById("dropzone");
  var fileInput = document.getElementById("file-input");
  var dirInput = document.getElementById("dir-input");
  var folderSelect = document.getElementById("target-folder");
  var queueCard = document.getElementById("queue");
  var list = document.getElementById("queue-list");
  var summary = document.getElementById("queue-summary");
  var overall = document.getElementById("queue-overall");
  var overallStats = document.getElementById("queue-stats");
  var baseTitle = document.title;
  var waitingNote = document.getElementById("waiting-note");
  var dialog = document.getElementById("dup-dialog");

  // The destination line and "open folder" link follow the folder picker.
  if (folderSelect) {
    folderSelect.addEventListener("change", function () {
      var opt = folderSelect.options[folderSelect.selectedIndex];
      var name = document.getElementById("dest-path").dataset.tenantName;
      document.getElementById("dest-text").textContent = folderSelect.value ? name + " / " + opt.textContent : name;
      var href = "/admin/videos?tenant=" + encodeURIComponent(tenant()) + (folderSelect.value ? "&folder=" + encodeURIComponent(folderSelect.value) : "");
      document.getElementById("dest-open").setAttribute("href", href);
    });
  }

  var items = load();
  var files = {};   // item id -> File (memory only)
  var uploads = {}; // item id -> active tus.Upload
  var paused = false;
  var dupAll = "";  // decision applied to all remaining duplicates
  var dupOpen = null;
  var rates = {};   // item id -> {t, b, bps}: upload speed, memory only

  // ---- persistence ----------------------------------------------------------------------------
  function load() {
    var arr = [];
    try { arr = JSON.parse(localStorage.getItem(STORE) || "[]"); } catch (e) { arr = []; }
    if (!Array.isArray(arr)) arr = [];
    // sidecars of a video that left the queue (cancelled) belong to nothing any more
    var ids = {};
    arr.forEach(function (it) { ids[it.id] = true; });
    arr = arr.filter(function (it) { return !(it.kind && it.parent && !ids[it.parent]); });
    arr.forEach(function (it) {
      if (it.status === "done" || it.status === "skipped") return;
      if (it.videoId && Date.now() - it.created > STATE_TTL) { // token expired: start over
        if (it.kind) { it.trackId = ""; } else { it.videoId = ""; }
        it.token = ""; it.progress = 0;
      }
      it.status = it.status === "failed" ? "failed" : "waiting"; // no File object after a reload
    });
    return arr;
  }
  function save() {
    try { localStorage.setItem(STORE, JSON.stringify(items)); } catch (e) { /* quota or private mode */ }
  }

  // ---- helpers ---------------------------------------------------------------------------------
  function ext(name) { var i = name.lastIndexOf("."); return i > 0 ? name.slice(i + 1).toLowerCase() : ""; }
  function isVideo(file) {
    return VIDEO_EXT.indexOf(ext(file.name)) >= 0 && (file.type === "" || OK_MIME.test(file.type));
  }
  function dirOf(path) { var i = path.lastIndexOf("/"); return i > 0 ? path.slice(0, i) : ""; }
  function stem(name) { var i = name.lastIndexOf("."); return i > 0 ? name.slice(0, i) : name; }
  // "lesson1.uz.srt" -> {kind: "subtitle", base: "lesson1", lang: "uz"}; null if not a sidecar type.
  // Possible (video name, language) pairs of a sidecar file, most specific first: "lesson1.uz.srt"
  // is Uzbek for "lesson1", or (if no such video) a subtitle for "lesson1.uz"; a subtitle without a
  // language code is for the video of the same name, in the language chosen on the page. Audio
  // always needs a code (the video's own audio is already in the default language).
  function sidecar(name) {
    var e = ext(name), kind = SUB_EXT.indexOf(e) >= 0 ? "subtitle" : AUD_EXT.indexOf(e) >= 0 ? "audio" : "";
    if (!kind) return null;
    var rest = stem(name), dot = rest.lastIndexOf("."), cands = [];
    var code = dot > 0 ? LANG_ALIAS[rest.slice(dot + 1).toLowerCase().split(/[-_]/)[0]] : "";
    if (code) cands.push({ base: rest.slice(0, dot), lang: code });
    if (kind === "subtitle") cands.push({ base: rest, lang: subLang() });
    if (!cands.length) return { kind: kind, reason: dot > 0 ? M.msgUnknownLang : M.msgNoLang };
    // "lesson1.xx.srt": looks like a mistyped language code; say so if no video matches at all
    var hint = !code && dot > 0 && /^[a-z]{2,3}([-_][a-z0-9]+)?$/i.test(rest.slice(dot + 1)) ? M.msgUnknownLang : "";
    return { kind: kind, cands: cands, hint: hint };
  }
  // Language of subtitles without a code in their name: the page's choice, remembered.
  var subLangSelect = document.getElementById("sub-lang");
  function subLang() { return (subLangSelect && subLangSelect.value) || "uz"; }
  if (subLangSelect) {
    var savedSubLang = null;
    try { savedSubLang = localStorage.getItem("admin-upload-sub-lang"); } catch (e) { /* private mode */ }
    var want = LANG_NAMES[savedSubLang] ? savedSubLang : (LANG_NAMES[document.documentElement.lang] ? document.documentElement.lang : "uz");
    Object.keys(LANG_NAMES).sort(function (a, b) { return LANG_NAMES[a].localeCompare(LANG_NAMES[b]); }).forEach(function (code) {
      var o = document.createElement("option"); o.value = code; o.textContent = LANG_NAMES[code] + " (" + code + ")";
      if (code === want) o.selected = true;
      subLangSelect.appendChild(o);
    });
    subLangSelect.addEventListener("change", function () {
      try { localStorage.setItem("admin-upload-sub-lang", subLangSelect.value); } catch (e) { /* private mode */ }
    });
  }
  function langName(code) { return LANG_NAMES[code] || code; }
  function humanBytes(n) {
    var u = ["B", "KiB", "MiB", "GiB", "TiB"], i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return (i ? n.toFixed(1) : n) + " " + u[i];
  }
  function clock(sec) { // 75 -> "1:15", 3725 -> "1:02:05"
    sec = Math.max(1, Math.round(sec));
    var h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
    return (h ? h + ":" + (m < 10 ? "0" : "") : "") + m + ":" + (s < 10 ? "0" : "") + s;
  }
  // "45% · 540.0 MiB / 1.2 GiB · 12.3 MiB/s · ~1:15 left"; speed and time left only while bytes move.
  function progressText(sent, size, bps) {
    var t = fmt(M.msgProgress, { pct: size ? Math.floor((sent / size) * 100) : 0, sent: humanBytes(sent), total: humanBytes(size) });
    if (bps > 0) t += " · " + humanBytes(bps) + "/s · " + fmt(M.msgEta, { eta: clock((size - sent) / bps) });
    return t;
  }
  // Smoothed speed from tus progress events; a resumed upload starts a new baseline at its offset.
  function sample(id, sent) {
    var now = Date.now(), r = rates[id];
    if (!r || sent < r.b) { rates[id] = { t: now, b: sent, bps: 0 }; return; }
    var dt = now - r.t;
    if (dt < 500) return;
    var inst = (sent - r.b) * 1000 / dt;
    r.bps = r.bps ? r.bps * 0.7 + inst * 0.3 : inst;
    r.t = now; r.b = sent;
  }
  function speed(id) { // no progress for 3 s: speed unknown (stalled or retrying)
    var r = rates[id];
    return r && Date.now() - r.t < 3000 ? r.bps : 0;
  }
  // An upload URL stored as http:// (a proxy that hid https from the server) would be blocked as
  // mixed content on this https page forever; resume it over https instead.
  function secureUrl(prev) {
    if (location.protocol === "https:" && /^http:/.test(prev.uploadUrl || "")) prev.uploadUrl = prev.uploadUrl.replace(/^http:/, "https:");
    return prev;
  }
  function fmt(tpl, vals) { return tpl.replace(/\{(\w+)\}/g, function (_, k) { return vals[k] !== undefined ? vals[k] : ""; }); }
  function uid() { return Date.now().toString(36) + Math.random().toString(36).slice(2, 10); }
  function tenant() { return app.dataset.tenant; }
  function baseFolder() { return folderSelect ? folderSelect.value : ""; }
  function find(id) { for (var i = 0; i < items.length; i++) if (items[i].id === id) return items[i]; return null; }
  function active() { return items.filter(function (it) { return it.status === "creating" || it.status === "uploading"; }).length; }

  function post(url, body, json) {
    var headers = { "X-CSRF-Token": csrf };
    if (json) headers["Content-Type"] = "application/json";
    else headers["Content-Type"] = "application/x-www-form-urlencoded";
    return fetch(url, { method: "POST", credentials: "same-origin", headers: headers, body: json ? JSON.stringify(body) : new URLSearchParams(body) })
      .then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { return { status: r.status, body: j }; }); });
  }

  // ---- adding files ----------------------------------------------------------------------------
  // entries: [{file, path}] where path is relative ("Course/Week 1/intro.mp4" or "intro.mp4").
  function addEntries(entries) {
    var t = tenant(), base = baseFolder(), fresh = [], sidecars = [];
    entries.forEach(function (e) {
      var key = [t, base, e.path, e.file.size, e.file.lastModified].join("|");
      var existing = items.filter(function (it) { return it.key === key; })[0];
      if (existing && existing.kind && !find(existing.parent)) { // its video was cancelled: attach anew
        items = items.filter(function (it) { return it !== existing; });
        existing = null;
      }
      if (existing) {
        if (existing.status === "waiting" || existing.status === "failed" || existing.status === "paused") {
          files[existing.id] = e.file; // the same file again: continue where it stopped
          existing.status = existing.kind ? "matched" : "queued";
          existing.error = "";
          if (!existing.kind && existing.folderId === undefined) fresh.push(existing); // its folders were never created
        }
        return; // done, skipped or running: nothing to do
      }
      var it = { id: uid(), key: key, tenant: t, base: base, path: e.path, dir: dirOf(e.path), name: e.file.name,
        size: e.file.size, progress: 0, created: Date.now(), status: "queued", error: "", videoId: "", token: "" };
      var sc = isVideo(e.file) ? null : sidecar(e.file.name);
      if (sc) {
        it.kind = sc.kind;
        if (sc.reason) { it.status = "skipped"; it.error = sc.reason; }
        else { it.cands = sc.cands; it.hint = sc.hint; files[it.id] = e.file; sidecars.push(it); }
      } else if (!isVideo(e.file)) {
        it.status = "skipped"; it.error = M.msgNotVideo;
      } else {
        files[it.id] = e.file;
        fresh.push(it);
      }
      items.push(it);
    });
    // Match sidecars to a video in the same folder with the same name (without extension).
    sidecars.forEach(function (sc) {
      var parent = null;
      sc.cands.some(function (c) {
        parent = items.filter(function (v) {
          return !v.kind && v.status !== "skipped" && v.tenant === sc.tenant && v.base === sc.base && v.dir === sc.dir &&
            stem(v.name).toLowerCase() === c.base.toLowerCase();
        }).pop() || null;
        if (parent) { sc.lang = c.lang; sc.stem = c.base; }
        return !!parent;
      });
      var hint = sc.hint;
      delete sc.cands; delete sc.hint;
      if (!parent) { sc.status = "skipped"; sc.error = hint || M.msgNoMatch; delete files[sc.id]; return; }
      sc.parent = parent.id;
      sc.status = "matched";
    });
    save(); render();
    ensureFolders(fresh).then(pump);
  }

  // Creates the folder paths of the new items on the server, then maps each item to its folder.
  function ensureFolders(fresh) {
    var byBase = {};
    fresh.forEach(function (it) {
      if (!it.dir) { it.folderId = it.base; return; }
      (byBase[it.base] = byBase[it.base] || {})[it.dir] = true;
    });
    var jobs = Object.keys(byBase).map(function (base) {
      var paths = Object.keys(byBase[base]);
      return post("/admin/upload/folders", { tenant_id: tenant(), parent_id: base, paths: paths }, true).then(function (res) {
        fresh.forEach(function (it) {
          if (it.base !== base || !it.dir) return;
          if (res.status === 200 && res.body.folders && res.body.folders[it.dir]) {
            it.folderId = res.body.folders[it.dir];
          } else {
            it.status = "failed"; it.error = (res.body && res.body.error) || M.msgError;
          }
        });
      });
    });
    return Promise.all(jobs).then(function () { save(); render(); });
  }

  // ---- the queue -------------------------------------------------------------------------------
  function pump() {
    if (paused) return;
    for (var i = 0; i < items.length && active() < MAX_PARALLEL; i++) {
      var it = items[i];
      if (!it.kind && it.status === "queued" && files[it.id] && it.folderId !== undefined) start(it);
    }
    // sidecars: as soon as their video exists on the server (subtitles are small: not limited)
    items.forEach(function (sc) {
      if (!sc.kind || sc.status !== "matched" || !files[sc.id]) return;
      var parent = find(sc.parent);
      if (!parent || parent.status === "skipped") { sc.status = "skipped"; sc.error = M.msgParentGone; save(); return; }
      if (parent.videoId && (sc.kind === "subtitle" || active() < MAX_PARALLEL)) startSidecar(sc, parent);
    });
    render();
  }

  function startSidecar(sc, parent) {
    sc.status = "uploading"; sc.videoId = parent.videoId;
    var file = files[sc.id];
    var fail = function (msg) { sc.status = "failed"; sc.error = msg || M.msgError; save(); pump(); };
    if (sc.kind === "subtitle") {
      var fd = new FormData();
      fd.append("language", sc.lang);
      fd.append("file", file, sc.name);
      fetch("/admin/videos/" + encodeURIComponent(parent.videoId) + "/subtitles", { method: "POST", credentials: "same-origin",
        headers: { "X-CSRF-Token": csrf, "Accept": "application/json" }, body: fd })
        .then(function (r) { return r.json().catch(function () { return {}; }).then(function (j) { return { status: r.status, body: j }; }); })
        .then(function (res) {
          if (res.status !== 200) { fail(res.body && res.body.error); return; }
          sc.trackId = res.body.id; sc.status = "done"; sc.progress = sc.size; sc.error = ""; save(); pump();
        }).catch(function (err) { fail(err.message); });
      save(); render();
      return;
    }
    var go = function () { uploadAudio(sc); };
    if (sc.trackId && sc.token) { go(); return; }
    post("/admin/videos/" + encodeURIComponent(parent.videoId) + "/audio", { language: sc.lang, size_bytes: sc.size }, true).then(function (res) {
      if (res.status !== 201) { fail(res.body && res.body.error); return; }
      sc.trackId = res.body.track.id; sc.token = res.body.token; sc.endpoint = res.body.endpoint; sc.created = Date.now();
      save(); go();
    }).catch(function (err) { fail(err.message); });
    save(); render();
  }

  function uploadAudio(sc) {
    var up = new window.tus.Upload(files[sc.id], {
      endpoint: sc.endpoint || "/v1/uploads/",
      headers: { Authorization: "Bearer " + sc.token },
      metadata: { track_id: sc.trackId, filename: sc.name },
      chunkSize: CHUNK,
      retryDelays: [0, 1000, 3000, 5000, 10000, 20000],
      storeFingerprintForResuming: true,
      removeFingerprintOnSuccess: true,
      fingerprint: function () { return Promise.resolve("admin-upload:" + sc.key + ":" + sc.trackId); },
      onProgress: function (sent) { sc.progress = sent; sample(sc.id, sent); scheduleRender(); },
      onError: function (err) {
        delete uploads[sc.id];
        sc.status = "failed"; sc.error = err && err.message ? err.message.split("\n")[0] : String(err); save(); pump();
      },
      onSuccess: function () {
        delete uploads[sc.id];
        sc.status = "done"; sc.progress = sc.size; sc.error = ""; save(); pump();
      }
    });
    uploads[sc.id] = up;
    up.findPreviousUploads().then(function (prev) {
      if (prev.length) up.resumeFromPreviousUpload(secureUrl(prev[0]));
      if (sc.status === "uploading") up.start();
    });
  }

  function start(it) {
    if (it.videoId) { upload(it); return; }
    it.status = "creating";
    post("/admin/upload/create", { tenant_id: it.tenant, folder_id: it.folderId || "", filename: it.name, size: String(it.size),
      on_duplicate: it.dup || "" }).then(function (res) {
      if (it.cancelled) { // cancelled while the video was being created: delete it again
        if (res.status === 201) cancelOnServer(res.body.video_id);
        return;
      }
      if (res.status === 201) {
        it.videoId = res.body.video_id; it.token = res.body.upload_token; it.endpoint = res.body.upload_url;
        it.title = res.body.title; it.created = Date.now();
        save();
        if (paused) { it.status = "paused"; render(); return; }
        upload(it);
      } else if (res.status === 409) {
        if (dupAll) { decide(it, dupAll); return; }
        it.status = "duplicate"; save(); render(); askDuplicate();
      } else {
        it.status = "failed"; it.error = (res.body && res.body.error) || ("HTTP " + res.status); save();
      }
      pump();
    }).catch(function (err) {
      it.status = "failed"; it.error = err.message; save(); pump();
    });
  }

  function upload(it) {
    var file = files[it.id];
    it.status = "uploading";
    var up = new window.tus.Upload(file, {
      endpoint: it.endpoint || "/v1/uploads/",
      headers: { Authorization: "Bearer " + it.token },
      metadata: { video_id: it.videoId, filename: it.name },
      chunkSize: CHUNK,
      retryDelays: [0, 1000, 3000, 5000, 10000, 20000],
      storeFingerprintForResuming: true,
      removeFingerprintOnSuccess: true,
      fingerprint: function () { return Promise.resolve("admin-upload:" + it.key + ":" + it.videoId); },
      onProgress: function (sent) { it.progress = sent; sample(it.id, sent); scheduleRender(); },
      onError: function (err) {
        delete uploads[it.id];
        it.status = "failed"; it.error = err && err.message ? err.message.split("\n")[0] : String(err);
        save(); pump();
      },
      onSuccess: function () {
        delete uploads[it.id];
        it.status = "done"; it.progress = it.size; it.error = "";
        save(); pump();
      }
    });
    uploads[it.id] = up;
    up.findPreviousUploads().then(function (prev) {
      if (prev.length) up.resumeFromPreviousUpload(secureUrl(prev[0]));
      if (it.status === "uploading") up.start();
    });
    save(); render();
  }

  // ---- duplicates ------------------------------------------------------------------------------
  function decide(it, choice) {
    if (choice === "skip") { it.status = "skipped"; it.error = M.msgDupSkipped; }
    else { it.dup = choice; it.status = "queued"; }
    save();
  }
  function askDuplicate() {
    if (dupOpen || !dialog) return;
    var it = items.filter(function (x) { return x.status === "duplicate"; })[0];
    if (!it) return;
    dupOpen = it;
    document.getElementById("dup-text").textContent = fmt(M.msgDupText, { name: it.name.replace(/\.[^.]+$/, "") });
    document.getElementById("dup-all").checked = false;
    dialog.showModal();
  }
  if (dialog) {
    dialog.addEventListener("close", function () {
      var choice = dialog.returnValue || "skip", it = dupOpen;
      dupOpen = null;
      if (document.getElementById("dup-all").checked) {
        dupAll = choice;
        items.forEach(function (x) { if (x.status === "duplicate") decide(x, choice); });
      } else if (it) {
        decide(it, choice);
      }
      render(); pump(); askDuplicate();
    });
  }

  // ---- toolbar ---------------------------------------------------------------------------------
  document.addEventListener("click", function (e) {
    var b = e.target.closest("[data-q]");
    if (b) {
      var q = b.getAttribute("data-q");
      if (q === "pause") {
        paused = true;
        Object.keys(uploads).forEach(function (id) { uploads[id].abort(false); delete uploads[id]; var it = find(id); if (it) it.status = "paused"; });
        items.forEach(function (it) { if (it.status === "queued") it.status = "paused"; });
      } else if (q === "resume") {
        paused = false;
        items.forEach(function (it) { if (it.status === "paused") it.status = files[it.id] ? (it.kind ? "matched" : "queued") : "waiting"; });
      } else if (q === "retry") {
        items.forEach(function (it) { if (it.status === "failed") { it.status = files[it.id] ? (it.kind ? "matched" : "queued") : "waiting"; it.error = ""; } });
      } else if (q === "cancel") {
        var open = items.filter(function (it) { return cancellable(it) && !(it.kind && find(it.parent) && cancellable(find(it.parent))); });
        if (!open.length || !window.confirm(fmt(M.msgCancelAll, { n: open.length }))) return;
        open.forEach(cancelItem);
      } else if (q === "clear") {
        items = items.filter(function (it) { return it.status !== "done" && it.status !== "skipped"; });
      }
      save(); render(); pump();
      return;
    }
    var c = e.target.closest("[data-cancel]");
    if (c) {
      var ci = find(c.getAttribute("data-cancel"));
      if (ci) { cancelItem(ci); save(); render(); pump(); }
      return;
    }
    var r = e.target.closest("[data-retry]");
    if (r) {
      var it = find(r.getAttribute("data-retry"));
      if (it) { it.status = files[it.id] ? (it.kind ? "matched" : "queued") : "waiting"; it.error = ""; save(); pump(); }
    }
  });

  // ---- cancelling ------------------------------------------------------------------------------
  // Stops an item for good: its tus upload is aborted, the video created for it is deleted on the
  // server (only while its upload is unfinished) and it leaves the queue with its sidecars.
  function cancelOnServer(videoId) { return post("/admin/upload/cancel", { video_id: videoId }); }
  function cancellable(it) { return it.status !== "done" && it.status !== "skipped"; }
  function cancelItem(it) {
    // the video's sidecars go too, uploaded ones included: they belong to the deleted video, and a
    // "done" row left behind would stop the same file from being attached when it is chosen again
    var gone = [it].concat(it.kind ? [] : items.filter(function (x) { return x.parent === it.id; }));
    gone.forEach(function (x) {
      if (uploads[x.id]) { uploads[x.id].abort(false); delete uploads[x.id]; }
      delete rates[x.id]; delete files[x.id];
      x.cancelled = true; // a create request still in flight deletes its video when it returns
    });
    items = items.filter(function (x) { return gone.indexOf(x) < 0; });
    if (!it.kind && it.videoId) {
      cancelOnServer(it.videoId).then(function (res) {
        if (res.status !== 409) return;
        // the last byte arrived just before the cancel: the video is kept, show it as uploaded
        gone.forEach(function (x) { x.cancelled = false; });
        it.status = "done"; it.progress = it.size; it.error = "";
        gone.forEach(function (x) { if (x === it || x.status === "done") items.push(x); });
        save(); render();
      });
    }
  }

  // ---- rendering -------------------------------------------------------------------------------
  var renderPending = false;
  function scheduleRender() {
    if (renderPending) return;
    renderPending = true;
    window.requestAnimationFrame(function () { renderPending = false; render(); });
  }

  function row(it) {
    var li = document.createElement("li");
    li.id = "q-" + it.id;
    // built with DOM APIs only: file names never become HTML
    var head = document.createElement("div"); head.className = "up-head";
    var name = document.createElement("span"); name.className = "up-name";
    var strong = document.createElement("strong"); name.appendChild(strong);
    var path = document.createElement("span"); path.className = "up-path muted small"; name.appendChild(path);
    var right = document.createElement("span"); right.className = "up-right";
    var status = document.createElement("span"); status.className = "badge up-status";
    var size = document.createElement("span"); size.className = "muted small up-size";
    right.appendChild(size); right.appendChild(status);
    head.appendChild(name); head.appendChild(right);
    var bar = document.createElement("progress"); bar.max = 100; bar.value = 0;
    var stats = document.createElement("div"); stats.className = "up-stats muted small";
    var foot = document.createElement("div"); foot.className = "up-foot small";
    li.appendChild(head); li.appendChild(bar); li.appendChild(stats); li.appendChild(foot);
    list.appendChild(li);
    return li;
  }

  function render() {
    queueCard.hidden = items.length === 0;
    var done = 0, skipped = 0, failed = 0, total = 0, bytes = 0, sent = 0, waiting = 0, bps = 0;
    items.forEach(function (it) {
      var li = document.getElementById("q-" + it.id) || row(it);
      li.dataset.status = it.status;
      li.dataset.path = it.path;
      li.dataset.kind = it.kind || "video";
      if (it.lang) li.dataset.lang = it.lang;
      if (it.videoId) li.dataset.videoId = it.videoId;
      li.querySelector("strong").textContent = it.name;
      var where = it.dir ? " · " + it.dir : "";
      if (it.kind && it.parent && find(it.parent)) {
        where = " → " + find(it.parent).name + " · " + fmt(it.kind === "audio" ? M.msgSidecarAudio : M.msgSidecarSub, { lang: langName(it.lang) });
      } else if (!it.kind) {
        var kids = items.filter(function (x) { return x.parent === it.id && x.status !== "skipped"; });
        if (kids.length) {
          where += " · " + fmt(M.msgAttached, { list: kids.map(function (x) {
            return langName(x.lang) + " (" + (x.kind === "audio" ? "audio" : x.name.split(".").pop().toUpperCase()) + ")";
          }).join(", ") });
        }
      }
      li.querySelector(".up-path").textContent = where;
      li.querySelector(".up-size").textContent = humanBytes(it.size);
      var st = li.querySelector(".up-status");
      st.textContent = M["msgSt" + it.status.charAt(0).toUpperCase() + it.status.slice(1)] || it.status;
      st.className = "badge up-status st-" + it.status;
      var pct = it.size ? Math.floor((it.progress / it.size) * 100) : 0;
      li.querySelector("progress").value = it.status === "done" ? 100 : pct;
      li.querySelector("progress").hidden = it.status === "skipped";
      if (it.status !== "uploading") delete rates[it.id];
      var moving = it.status === "uploading" || ((it.status === "paused" || it.status === "waiting" || it.status === "failed") && it.progress > 0);
      li.querySelector(".up-stats").textContent = moving ? progressText(it.progress, it.size, speed(it.id)) : "";
      bps += speed(it.id);
      var foot = li.querySelector(".up-foot");
      foot.textContent = "";
      if (it.error) { var er = document.createElement("span"); er.className = "reason"; er.textContent = it.error + " "; foot.appendChild(er); }
      if (it.status === "failed") {
        var rb = document.createElement("button"); rb.type = "button"; rb.className = "btn btn-sm"; rb.textContent = M.msgRetry;
        rb.setAttribute("data-retry", it.id); foot.appendChild(rb);
      }
      if (cancellable(it)) {
        var cb = document.createElement("button"); cb.type = "button"; cb.className = "btn btn-sm btn-ghost btn-danger"; cb.textContent = M.msgCancel;
        cb.setAttribute("data-cancel", it.id); foot.appendChild(cb);
      }
      if (it.status === "done" && it.videoId && !it.kind) {
        var a = document.createElement("a"); a.href = "/admin/videos/" + it.videoId; a.textContent = M.msgOpen; foot.appendChild(a);
      }
      if (it.status === "skipped") { skipped++; return; }
      total++; bytes += it.size; sent += it.status === "done" ? it.size : it.progress;
      if (it.status === "done") done++;
      if (it.status === "failed") failed++;
      if (it.status === "waiting") waiting++;
    });
    // remove rows of cleared items
    Array.prototype.slice.call(list.children).forEach(function (li) { if (!find(li.id.slice(2))) li.remove(); });
    summary.textContent = fmt(M.msgSummary, { done: done, total: total, skipped: skipped, failed: failed });
    overall.value = bytes ? Math.floor((sent / bytes) * 100) : 0;
    var busy = active() > 0;
    overallStats.textContent = bytes && done < total ? progressText(sent, bytes, bps) : "";
    document.title = busy && bytes ? Math.floor((sent / bytes) * 100) + "% · " + baseTitle : baseTitle;
    waitingNote.hidden = waiting === 0;
    waitingNote.querySelector("span").textContent = fmt(M.msgWaitingNote, { n: waiting });
    app.dataset.state = JSON.stringify({ done: done, total: total, skipped: skipped, failed: failed, waiting: waiting, active: active() });
  }

  // ---- inputs: picker, folder picker, drag and drop --------------------------------------------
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
  ["dragenter", "dragover"].forEach(function (ev) {
    zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.add("over"); });
  });
  ["dragleave", "drop"].forEach(function (ev) {
    zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.remove("over"); });
  });

  // Walks a dropped directory; readEntries returns batches, so it is called until empty.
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
          if (!batch.length) {
            Promise.all(all.map(function (e) { return walk(e, out); })).then(resolve);
            return;
          }
          all = all.concat(Array.prototype.slice.call(batch));
          next();
        }, function () { resolve(); });
      })();
    });
  }

  zone.addEventListener("drop", function (e) {
    var dt = e.dataTransfer;
    var entries = [];
    if (dt.items && dt.items.length && dt.items[0].webkitGetAsEntry) {
      // Take all entries synchronously: the item list is only valid during the event.
      for (var i = 0; i < dt.items.length; i++) {
        var en = dt.items[i].kind === "file" ? dt.items[i].webkitGetAsEntry() : null;
        if (en) entries.push(en);
      }
    }
    if (!entries.length) {
      addEntries(Array.prototype.map.call(dt.files, function (f) { return { file: f, path: f.name }; }));
      return;
    }
    var out = [];
    Promise.all(entries.map(function (en) { return walk(en, out); })).then(function () { addEntries(out); });
  });

  // Speed and time left also change while no progress event arrives (a stalled connection).
  setInterval(function () { if (active() > 0) scheduleRender(); }, 1000);

  window.addEventListener("beforeunload", function (e) {
    if (active() > 0) { e.preventDefault(); e.returnValue = ""; }
  });

  render();
})();
