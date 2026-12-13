/* Upload manager (Phase 16): one queue for the whole admin panel, shown in a floating widget.
 *
 * The panel navigates with hx-boost, so this script and the widget (#upload-widget, hx-preserve)
 * live as long as the tab: uploads keep running while the user moves between pages and through
 * back/forward. Pages talk to it through window.uploadManager (upload page, Finder drops, the
 * audio-track form).
 *
 * - Files, multiple files and whole (nested) folders; only video files are queued (extension +
 *   MIME), the server checks every upload with ffprobe anyway. Folder structure is recreated
 *   below the destination folder (POST /admin/upload/folders); titles are the file names.
 * - At most MAX_PARALLEL uploads at once; pause/resume all, retry, cancel one or all (cancelling
 *   deletes the video created for an unfinished upload).
 * - The queue is kept in localStorage, per user. Browsers do not keep file handles across a
 *   reload, so after a reload unfinished items wait until the same files are chosen again
 *   (matched by path or name, size and modification time) and continue from the server's offset.
 * - Every (re)start of an upload that exists on the server asks for a fresh upload token
 *   (POST /admin/upload/token): tokens are bound to the signed-in user and die on logout.
 * - 401 upload_token_revoked (signed out, session ended, role changed) or an ended session
 *   stops everything with a clear message; nothing is lost: the server keeps the bytes it has.
 * - While bytes move, POST /admin/session/keepalive every minute keeps the session alive (the
 *   server extends it only if it saw upload bytes recently; a paused upload does not).
 * - Duplicate names ask: skip, replace or keep both. Sidecars ("lesson1.uz.srt",
 *   "lesson1.ru.m4a") attach to the video of the same name in the same folder.
 * No inline handlers or styles (strict CSP); file names never become HTML.
 */
(function () {
  "use strict";
  var W = document.getElementById("upload-widget");
  if (!W || !window.tus || !window.tusSafe || window.uploadManager) return;
  var M = W.dataset;
  var csrf = (document.querySelector('meta[name="csrf-token"]') || {}).content || "";
  var STORE = "admin-upload-queue:v2:" + (M.user || "");
  var UI_STORE = "admin-upload-widget";
  var MAX_PARALLEL = 3;
  var KEEPALIVE_MS = 60 * 1000;
  var HIDE_AFTER_MS = 4000;
  var VIDEO_EXT = ["mp4", "m4v", "mov", "mkv", "webm", "avi", "mpg", "mpeg", "ts", "mts", "m2ts", "3gp", "wmv", "flv", "ogv"];
  var OK_MIME = /^(video\/|application\/(x-matroska|mp4|vnd\.rn-realmedia|octet-stream)$)/;
  var SUB_EXT = ["srt", "vtt"];
  var AUD_EXT = ["m4a", "mp3", "aac", "wav", "ogg", "opus", "flac", "mka"];
  var PENDING = { queued: 1, creating: 1, uploading: 1, paused: 1, failed: 1, waiting: 1, duplicate: 1, matched: 1 };

  var items = load();
  var files = {};   // item id -> File (memory only)
  var uploads = {}; // item id -> tusSafe handle
  var rates = {};   // item id -> {t, b, bps}
  var paused = false;
  var dupAll = "", dupOpen = null;
  var langs = null; // {alias, names} for sidecar names, loaded on first use
  var halted = "";  // message when the session ended or uploads were revoked
  var subs = [];
  var interrupted = items.filter(function (it) { return it.status === "waiting"; }).length;
  var unmatched = 0;
  var lastActiveAt = 0, lastKeepalive = 0;

  // ---- persistence ----------------------------------------------------------------------------
  function load() {
    var arr = [];
    try {
      var raw = localStorage.getItem(STORE);
      var old = localStorage.getItem("admin-upload-queue:v1"); // before Phase 16: one queue per browser
      if (raw === null && old !== null) { raw = old; localStorage.removeItem("admin-upload-queue:v1"); }
      arr = JSON.parse(raw || "[]");
    } catch (e) { arr = []; }
    if (!Array.isArray(arr)) arr = [];
    var ids = {};
    arr.forEach(function (it) { ids[it.id] = true; });
    arr = arr.filter(function (it) { return it && it.id && !(it.kind && it.parent && !ids[it.parent]); });
    arr.forEach(function (it) {
      if (it.lm === undefined) it.lm = Number(String(it.key || "").split("|").pop()) || 0;
      it.fresh = false; // tokens are refreshed before an upload (re)starts
      if (it.status === "done" || it.status === "skipped") return;
      it.status = it.status === "failed" ? "failed" : "waiting"; // no File object after a reload
    });
    return arr;
  }
  function save() {
    try {
      localStorage.setItem(STORE, JSON.stringify(items.map(function (it) {
        var o = {};
        Object.keys(it).forEach(function (k) { if (k !== "fresh" && k !== "cancelled") o[k] = it[k]; });
        return o;
      })));
    } catch (e) { /* quota or private mode */ }
  }

  // saveSoon stores progress at most once a second, so a reload shows where each file stood.
  var lastSave = 0;
  function saveSoon() { var now = Date.now(); if (now - lastSave >= 1000) { lastSave = now; save(); } }

  // ---- helpers ---------------------------------------------------------------------------------
  function ext(name) { var i = name.lastIndexOf("."); return i > 0 ? name.slice(i + 1).toLowerCase() : ""; }
  function isVideo(file) { return VIDEO_EXT.indexOf(ext(file.name)) >= 0 && (file.type === "" || OK_MIME.test(file.type)); }
  function isSidecarName(name) { var e = ext(name); return SUB_EXT.indexOf(e) >= 0 || AUD_EXT.indexOf(e) >= 0; }
  function dirOf(path) { var i = path.lastIndexOf("/"); return i > 0 ? path.slice(0, i) : ""; }
  function stem(name) { var i = name.lastIndexOf("."); return i > 0 ? name.slice(0, i) : name; }
  function fmt(tpl, vals) { return String(tpl || "").replace(/\{(\w+)\}/g, function (_, k) { return vals[k] !== undefined ? vals[k] : ""; }); }
  function uid() { return Date.now().toString(36) + Math.random().toString(36).slice(2, 10); }
  function find(id) { for (var i = 0; i < items.length; i++) if (items[i].id === id) return items[i]; return null; }
  function active() { return items.filter(function (it) { return it.status === "creating" || it.status === "uploading"; }).length; }
  function pending() { return items.filter(function (it) { return PENDING[it.status]; }).length; }
  function humanBytes(n) {
    var u = ["B", "KiB", "MiB", "GiB", "TiB"], i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return (i ? n.toFixed(1) : n) + " " + u[i];
  }
  function clock(sec) {
    sec = Math.max(1, Math.round(sec));
    var h = Math.floor(sec / 3600), m = Math.floor(sec / 60) % 60, s = sec % 60;
    return (h ? h + ":" + (m < 10 ? "0" : "") : "") + m + ":" + (s < 10 ? "0" : "") + s;
  }
  function progressText(sent, size, bps) {
    var t = fmt(M.msgProgress, { pct: size ? Math.floor((sent / size) * 100) : 0, sent: humanBytes(sent), total: humanBytes(size) });
    if (bps > 0) t += " · " + humanBytes(bps) + "/s · " + fmt(M.msgEta, { eta: clock((size - sent) / bps) });
    return t;
  }
  function sample(id, sent) {
    var now = Date.now(), r = rates[id];
    lastActiveAt = now;
    if (!r || sent < r.b) { rates[id] = { t: now, b: sent, bps: 0 }; return; }
    var dt = now - r.t;
    if (dt < 500) return;
    var inst = (sent - r.b) * 1000 / dt;
    r.bps = r.bps ? r.bps * 0.7 + inst * 0.3 : inst;
    r.t = now; r.b = sent;
  }
  function speed(id) { var r = rates[id]; return r && Date.now() - r.t < 3000 ? r.bps : 0; }
  function folderURL(it) {
    var q = "tenant=" + encodeURIComponent(it.tenant || "");
    var f = it.folderId !== undefined && it.folderId !== "" ? it.folderId : it.base;
    return "/admin/videos?" + q + (f ? "&folder=" + encodeURIComponent(f) : "");
  }

  function post(url, body, json) {
    var headers = { "X-CSRF-Token": csrf, "Accept": "application/json" };
    headers["Content-Type"] = json ? "application/json" : "application/x-www-form-urlencoded";
    return fetch(url, { method: "POST", credentials: "same-origin", headers: headers, body: json ? JSON.stringify(body) : new URLSearchParams(body) })
      .then(function (r) {
        return r.json().catch(function () { return {}; }).then(function (j) {
          // a POST without a live session is refused before the handler runs (403 HTML page)
          // (session ended, CSRF of an old session, or the upload permission was withdrawn)
          if (r.status === 403 && !(j && j.error)) halt(M.msgRevoked);
          return { status: r.status, body: j };
        });
      });
  }

  // ---- sidecar languages ---------------------------------------------------------------------
  function loadLangs() {
    if (langs) return Promise.resolve(langs);
    return fetch("/admin/upload/langs", { credentials: "same-origin", headers: { "Accept": "application/json" } })
      .then(function (r) { return r.ok ? r.json() : {}; })
      .catch(function () { return {}; })
      .then(function (j) { langs = { alias: j.alias || {}, names: j.names || {} }; return langs; });
  }
  function langName(code) { return (langs && langs.names[code]) || code; }
  function sidecar(name, subLang) {
    var e = ext(name), kind = SUB_EXT.indexOf(e) >= 0 ? "subtitle" : AUD_EXT.indexOf(e) >= 0 ? "audio" : "";
    if (!kind) return null;
    var rest = stem(name), dot = rest.lastIndexOf("."), cands = [];
    var code = dot > 0 ? langs.alias[rest.slice(dot + 1).toLowerCase().split(/[-_]/)[0]] : "";
    if (code) cands.push({ base: rest.slice(0, dot), lang: code });
    if (kind === "subtitle") cands.push({ base: rest, lang: subLang || "uz" });
    if (!cands.length) return { kind: kind, reason: dot > 0 ? M.msgUnknownLang : M.msgNoLang };
    var hint = !code && dot > 0 && /^[a-z]{2,3}([-_][a-z0-9]+)?$/i.test(rest.slice(dot + 1)) ? M.msgUnknownLang : "";
    return { kind: kind, cands: cands, hint: hint };
  }

  // ---- adding files ----------------------------------------------------------------------------
  // The waiting/failed/paused items a file belongs to: the same path, else the same name (both with
  // the same size and modification time) — after a reload the user may pick single files instead of
  // the folder. any (the widget's "choose the same files"): every such item, whatever its
  // destination (one file may have been queued for two folders); otherwise only the item of this
  // destination, so adding a file to another folder never resumes the old folder's upload.
  function matchExisting(e, t, base, any) {
    var key = [t, base, e.path, e.file.size, e.file.lastModified].join("|");
    var exact = items.filter(function (it) { return it.key === key; })[0];
    if (exact && !any) return [exact];
    var loose = items.filter(function (it) {
      return !files[it.id] && (it.status === "waiting" || it.status === "failed" || it.status === "paused") &&
        it.name === e.file.name && it.size === e.file.size && it.lm === e.file.lastModified &&
        (any || (it.tenant === t && it.base === base));
    });
    if (exact && loose.indexOf(exact) < 0) loose.unshift(exact);
    return any ? loose : loose.slice(0, 1);
  }
  function attach(existing, file, fresh) {
    if (existing.status !== "waiting" && existing.status !== "failed" && existing.status !== "paused") return;
    files[existing.id] = file;
    existing.status = existing.kind && !existing.standalone ? "matched" : "queued";
    existing.error = "";
    if (!existing.kind && existing.folderId === undefined) fresh.push(existing);
  }

  // add queues entries ([{file, path}], path relative: "Course/Week 1/intro.mp4") for tenant t
  // below folder base ("" = top level). opts.subLang: language of subtitles without a code;
  // opts.onlyKnown: only resume items already in the queue (the widget's "choose files").
  function add(entries, opts) {
    opts = opts || {};
    return loadLangs().then(function () { addNow(entries, opts); });
  }
  function addNow(entries, opts) {
    var t = opts.tenant || "", base = opts.base || "", fresh = [], sidecars = [];
    unmatched = 0;
    entries.forEach(function (e) {
      var found = matchExisting(e, t, base, !!opts.onlyKnown).filter(function (x) {
        if (x.kind && x.parent && !find(x.parent)) { // a sidecar whose video is gone
          items = items.filter(function (it) { return it !== x; });
          return false;
        }
        return true;
      });
      if (found.length) { found.forEach(function (x) { attach(x, e.file, fresh); }); return; }
      if (opts.onlyKnown) { unmatched++; return; }
      var it = { id: uid(), key: [t, base, e.path, e.file.size, e.file.lastModified].join("|"), tenant: t, base: base,
        path: e.path, dir: dirOf(e.path), name: e.file.name, size: e.file.size, lm: e.file.lastModified, progress: 0,
        created: Date.now(), status: "queued", error: "", videoId: "", token: "" };
      var sc = isVideo(e.file) ? null : sidecar(e.file.name, opts.subLang);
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
    if (fresh.length || sidecars.length) halted = "";
    interrupted = items.filter(function (it) { return it.status === "waiting"; }).length;
    save(); changed();
    ensureFolders(fresh).then(pump);
  }

  // addTrack queues the upload of an extra audio language created on the video page.
  function addTrack(file, track) {
    var it = { id: uid(), key: ["track", track.videoId, track.trackId, file.size, file.lastModified].join("|"), tenant: track.tenantId || "",
      base: "", path: file.name, dir: "", name: file.name, size: file.size, lm: file.lastModified, progress: 0, created: Date.now(),
      status: "queued", error: "", kind: "audio", lang: track.lang || "", videoId: track.videoId, trackId: track.trackId,
      token: track.token, fresh: true, standalone: true };
    files[it.id] = file;
    items.push(it);
    save(); changed(); pump();
    return it.id;
  }

  function ensureFolders(fresh) {
    var byKey = {};
    fresh.forEach(function (it) {
      if (!it.dir) { it.folderId = it.base; return; }
      var k = it.tenant + "|" + it.base;
      (byKey[k] = byKey[k] || { tenant: it.tenant, base: it.base, paths: {} }).paths[it.dir] = true;
    });
    var jobs = Object.keys(byKey).map(function (k) {
      var g = byKey[k];
      return post("/admin/upload/folders", { tenant_id: g.tenant, parent_id: g.base, paths: Object.keys(g.paths) }, true).then(function (res) {
        fresh.forEach(function (it) {
          if (it.tenant !== g.tenant || it.base !== g.base || !it.dir) return;
          if (res.status === 200 && res.body.folders && res.body.folders[it.dir]) it.folderId = res.body.folders[it.dir];
          else { it.status = "failed"; it.error = (res.body && res.body.error) || M.msgError; }
        });
      }).catch(function () {
        fresh.forEach(function (it) { if (it.tenant === g.tenant && it.base === g.base && it.dir) { it.status = "failed"; it.error = M.msgError; } });
      });
    });
    return Promise.all(jobs).then(function () { save(); changed(); });
  }

  // ---- the queue -------------------------------------------------------------------------------
  function pump() {
    if (paused || halted) { changed(); return; }
    for (var i = 0; i < items.length && active() < MAX_PARALLEL; i++) {
      var it = items[i];
      if (!files[it.id]) continue;
      if (!it.kind && it.status === "queued" && it.folderId !== undefined) start(it);
      else if (it.standalone && it.status === "queued") startTrack(it);
    }
    items.forEach(function (sc) {
      if (!sc.kind || sc.standalone || sc.status !== "matched" || !files[sc.id]) return;
      var parent = find(sc.parent);
      if (!parent || parent.status === "skipped") { sc.status = "skipped"; sc.error = M.msgParentGone; save(); return; }
      if (parent.videoId && (sc.kind === "subtitle" || active() < MAX_PARALLEL)) startSidecar(sc, parent);
    });
    changed();
  }

  // fresh asks the server for a new upload token of an upload it already knows.
  function refreshToken(x) {
    if (x.fresh && x.token) return Promise.resolve(true);
    var body = { video_id: x.videoId };
    if (x.kind === "audio") body.track_id = x.trackId;
    return post("/admin/upload/token", body).then(function (res) {
      if (res.status === 200) {
        x.token = res.body.upload_token; x.uploadUrl = res.body.upload_url; x.fresh = true; save();
        return true;
      }
      if (res.status === 409) { x.status = "done"; x.progress = x.size; x.error = ""; save(); pump(); return false; }
      if (res.status === 404) { // the video is gone (deleted, or a stale queue): start over
        if (x.kind === "audio") { x.status = "failed"; x.error = M.msgParentGone; }
        else { x.videoId = ""; x.token = ""; x.uploadUrl = ""; x.progress = 0; x.status = "queued"; }
        save(); pump(); return false;
      }
      if (!halted) { x.status = "failed"; x.error = (res.body && res.body.error) || M.msgError; save(); pump(); }
      return false;
    }, function (err) { x.status = "failed"; x.error = err.message; save(); pump(); return false; });
  }

  function start(it) {
    if (it.videoId) { it.status = "creating"; refreshToken(it).then(function (ok) { if (ok) upload(it); }); return; }
    it.status = "creating";
    // createPending survives a reload: if the page went away before the answer arrived, the
    // server may already have created the video, so the next attempt asks to adopt it.
    var adopt = it.createPending ? "1" : "";
    it.createPending = true; save();
    post("/admin/upload/create", { tenant_id: it.tenant, folder_id: it.folderId || "", filename: it.name, size: String(it.size),
      on_duplicate: it.dup || "", adopt: adopt }).then(function (res) {
      delete it.createPending;
      if (it.cancelled) { if (res.status === 201) cancelOnServer(res.body.video_id); return; }
      if (res.status === 201) {
        it.videoId = res.body.video_id; it.token = res.body.upload_token; it.fresh = true;
        it.uploadUrl = ""; it.title = res.body.title; it.created = Date.now();
        save();
        if (paused || halted) { it.status = "paused"; changed(); return; }
        upload(it);
      } else if (res.status === 409) {
        if (dupAll) { decide(it, dupAll); pump(); return; }
        it.status = "duplicate"; save(); changed(); askDuplicate();
      } else if (!halted) {
        it.status = "failed"; it.error = (res.body && res.body.error) || ("HTTP " + res.status); save();
      }
      pump();
    }).catch(function (err) { it.status = "failed"; it.error = err.message; save(); pump(); });
  }

  function upload(it) {
    if (it.status !== "creating" && it.status !== "uploading" && it.status !== "queued") return;
    it.status = "uploading";
    tusUpload(it, it.videoId, { video_id: it.videoId, filename: it.name });
    save(); changed();
  }

  function startTrack(it) {
    it.status = "creating";
    refreshToken(it).then(function (ok) {
      if (!ok || it.status !== "creating") return;
      it.status = "uploading";
      tusUpload(it, it.trackId, { track_id: it.trackId, filename: it.name });
      save(); changed();
    });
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
      save(); changed();
      return;
    }
    var go = function () { tusUpload(sc, sc.trackId, { track_id: sc.trackId, filename: sc.name }); };
    if (sc.trackId) {
      refreshToken(sc).then(function (ok) { if (ok && sc.status === "uploading") go(); });
      return;
    }
    post("/admin/videos/" + encodeURIComponent(parent.videoId) + "/audio", { language: sc.lang, size_bytes: sc.size }, true).then(function (res) {
      if (res.status !== 201) { fail(res.body && res.body.error); return; }
      sc.trackId = res.body.track.id; sc.token = res.body.token; sc.fresh = true; sc.created = Date.now();
      save(); go();
    }).catch(function (err) { fail(err.message); });
    save(); changed();
  }

  function errStatus(err) { var r = err && err.originalResponse; return r ? r.getStatus() : 0; }
  function errBody(err) { var r = err && err.originalResponse; try { return r ? String(r.getBody() || "") : ""; } catch (e) { return ""; } }

  // tusUpload sends x to its tus upload id: chunked, retried from the server's offset, one PATCH in
  // flight per upload across tabs (tus-safe.js). The upload URL is known from the id, so a reload
  // or a new token always continues the same upload (no client-side fingerprints).
  function tusUpload(x, uploadId, metadata) {
    if (uploads[x.id]) return;
    var busy = false, h;
    var forget = function () { if (uploads[x.id] === h) delete uploads[x.id]; };
    h = window.tusSafe.run(uploadId, function (done) {
      if (x.status !== "uploading") { done(); forget(); return null; }
      if (x.error === M.msgOtherTab) x.error = "";
      var up = new window.tus.Upload(files[x.id], window.tusSafe.options({
        endpoint: "/v1/uploads/",
        uploadUrl: x.uploadUrl || (x.progress > 0 ? "/v1/uploads/" + uploadId : null),
        headers: { Authorization: "Bearer " + x.token },
        metadata: metadata,
        storeFingerprintForResuming: false,
        onUploadUrlAvailable: function () { x.uploadUrl = "/v1/uploads/" + uploadId; save(); },
        onProgress: function (sent) { x.progress = sent; sample(x.id, sent); scheduleRender(); saveSoon(); },
        onError: function (err) {
          done(); forget();
          if (errStatus(err) === 401) {
            x.fresh = false; x.status = "paused";
            halt(/upload_token_revoked/.test(errBody(err)) ? M.msgRevoked : M.msgSessionEnded);
            return;
          }
          x.status = "failed"; x.error = err && err.message ? err.message.split("\n")[0] : String(err);
          save(); pump();
        },
        onSuccess: function () {
          done(); forget();
          x.status = "done"; x.progress = x.size; x.error = "";
          save(); pump();
        }
      }));
      up.start();
      return up;
    }, function () {
      busy = true; forget();
      x.error = M.msgOtherTab; scheduleRender();
      setTimeout(function () { if (x.status === "uploading" && !uploads[x.id]) tusUpload(x, uploadId, metadata); }, 5000);
    });
    if (!busy) uploads[x.id] = h;
  }

  // halt stops every upload with a message (session ended, uploads revoked). Bytes on the server
  // stay; after signing in again the same files continue from there.
  function halt(msg) {
    if (halted) return;
    halted = msg;
    Object.keys(uploads).forEach(function (id) { uploads[id].abort(); delete uploads[id]; });
    items.forEach(function (it) {
      if (it.status === "uploading" || it.status === "creating" || it.status === "queued" || it.status === "matched") it.status = "paused";
      it.fresh = false;
    });
    save(); setMode(mode === "minimized" ? "collapsed" : mode); changed();
  }

  // ---- duplicates ------------------------------------------------------------------------------
  var dialog = document.getElementById("dup-dialog");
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
      changed(); pump(); askDuplicate();
    });
  }

  // ---- commands --------------------------------------------------------------------------------
  function requeue(it) { return files[it.id] ? (it.kind && !it.standalone ? "matched" : "queued") : "waiting"; }
  function pauseAll() {
    paused = true;
    Object.keys(uploads).forEach(function (id) { uploads[id].abort(); delete uploads[id]; var it = find(id); if (it) it.status = "paused"; });
    items.forEach(function (it) { if (it.status === "queued" || it.status === "matched") it.status = "paused"; });
  }
  function resumeAll() {
    paused = false; halted = "";
    items.forEach(function (it) { if (it.status === "paused") it.status = requeue(it); });
  }
  function retryAll() {
    halted = "";
    items.forEach(function (it) { if (it.status === "failed") { it.status = requeue(it); it.error = ""; } });
  }
  function retry(id) { var it = find(id); if (it) { halted = ""; it.status = requeue(it); it.error = ""; } }
  function cancelOnServer(videoId) { return post("/admin/upload/cancel", { video_id: videoId }); }
  function cancellable(it) { return it.status !== "done" && it.status !== "skipped"; }
  function cancelItem(it) {
    var gone = [it].concat(it.kind ? [] : items.filter(function (x) { return x.parent === it.id; }));
    gone.forEach(function (x) {
      if (uploads[x.id]) { uploads[x.id].abort(); delete uploads[x.id]; }
      delete rates[x.id]; delete files[x.id];
      x.cancelled = true;
    });
    items = items.filter(function (x) { return gone.indexOf(x) < 0; });
    if (!it.kind && it.videoId) {
      cancelOnServer(it.videoId).then(function (res) {
        if (res.status !== 409) return;
        gone.forEach(function (x) { x.cancelled = false; });
        it.status = "done"; it.progress = it.size; it.error = "";
        gone.forEach(function (x) { if (x === it || x.status === "done") items.push(x); });
        save(); changed();
      });
    }
  }
  function cancelAll() {
    var open = items.filter(function (it) { return cancellable(it) && !(it.kind && find(it.parent) && cancellable(find(it.parent))); });
    if (!open.length || !window.confirm(fmt(M.msgCancelAll, { n: open.length }))) return false;
    open.forEach(cancelItem);
    interrupted = 0;
    return true;
  }
  function clearDone() { items = items.filter(function (it) { return it.status !== "done" && it.status !== "skipped"; }); }

  document.addEventListener("click", function (e) {
    var b = e.target.closest("[data-q]");
    if (b) {
      var q = b.getAttribute("data-q");
      if (q === "pause") pauseAll();
      else if (q === "resume") resumeAll();
      else if (q === "retry") retryAll();
      else if (q === "cancel") { if (!cancelAll()) return; }
      else if (q === "clear") clearDone();
      save(); changed(); pump();
      return;
    }
    var c = e.target.closest("[data-cancel]");
    if (c) { var ci = find(c.getAttribute("data-cancel")); if (ci) { cancelItem(ci); save(); changed(); pump(); } return; }
    var r = e.target.closest("[data-retry]");
    if (r) { retry(r.getAttribute("data-retry")); save(); pump(); }
  });

  // ---- keepalive -------------------------------------------------------------------------------
  // The server extends the session only if it saw upload bytes of this user in the last two
  // minutes; this request alone keeps nothing alive. A refused request means the session is gone.
  setInterval(function () {
    var now = Date.now();
    if (halted || active() === 0 || now - lastActiveAt > 2 * KEEPALIVE_MS || now - lastKeepalive < KEEPALIVE_MS) return;
    lastKeepalive = now;
    fetch("/admin/session/keepalive", { method: "POST", credentials: "same-origin", headers: { "X-CSRF-Token": csrf, "Accept": "application/json" } })
      .then(function (r) { if (r.status === 403 || r.status === 401) halt(M.msgSessionEnded); })
      .catch(function () { /* offline: tus retries; the next tick tries again */ });
  }, 5000);

  // ---- widget ----------------------------------------------------------------------------------
  var mode = "collapsed";
  try { mode = localStorage.getItem(UI_STORE) || "collapsed"; } catch (e) { /* private mode */ }
  if (["collapsed", "expanded", "minimized"].indexOf(mode) < 0) mode = "collapsed";
  var toggleBtn = W.querySelector('[data-upw="toggle"]');
  var panel = document.getElementById("upw-panel");
  var hideTimer = null, shown = false;

  function setMode(m) {
    mode = m;
    try { localStorage.setItem(UI_STORE, m); } catch (e) { /* private mode */ }
    W.dataset.mode = m;
    panel.hidden = m !== "expanded";
    toggleBtn.setAttribute("aria-expanded", m === "expanded" ? "true" : "false");
    var label = m === "expanded" ? M.msgCollapse : M.msgExpand;
    toggleBtn.title = label;
  }
  W.addEventListener("click", function (e) {
    var b = e.target.closest("[data-upw]");
    if (!b) return;
    var a = b.getAttribute("data-upw");
    if (a === "toggle") setMode(mode === "expanded" ? "collapsed" : "expanded");
    else if (a === "minimize") setMode("minimized");
    else if (a === "pick-files") W.querySelector("[data-upw-files]").click();
    else if (a === "pick-folder") W.querySelector("[data-upw-dir]").click();
    render();
  });
  W.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && mode === "expanded") { setMode("collapsed"); toggleBtn.focus(); render(); }
  });
  ["[data-upw-files]", "[data-upw-dir]"].forEach(function (sel) {
    var input = W.querySelector(sel);
    input.addEventListener("change", function () {
      var out = Array.prototype.map.call(input.files, function (f) { return { file: f, path: f.webkitRelativePath || f.name }; });
      input.value = "";
      if (out.length) add(out, { onlyKnown: true });
    });
  });

  var renderPending = false;
  function scheduleRender() {
    if (renderPending) return;
    renderPending = true;
    window.requestAnimationFrame(function () { renderPending = false; render(); });
  }
  function changed() { scheduleRender(); }

  // row builds one queue row (DOM APIs only: file names never become HTML).
  function row(list, it) {
    var li = document.createElement("li");
    li.dataset.id = it.id;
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

  // renderList keeps list (a <ul>) in sync with the queue; opts.idPrefix gives rows stable ids.
  function renderList(list, opts) {
    opts = opts || {};
    var byId = {};
    Array.prototype.forEach.call(list.children, function (li) { byId[li.dataset.id] = li; });
    items.forEach(function (it) {
      var li = byId[it.id] || row(list, it);
      delete byId[it.id];
      if (opts.idPrefix) li.id = opts.idPrefix + it.id;
      li.dataset.status = it.status;
      li.dataset.path = it.path;
      li.dataset.kind = it.kind || "video";
      if (it.lang) li.dataset.lang = it.lang;
      if (it.videoId) li.dataset.videoId = it.videoId;
      li.querySelector("strong").textContent = it.name;
      var where = it.dir ? " · " + it.dir : "";
      var parent = it.parent && find(it.parent);
      if (it.kind && parent) {
        where = " → " + parent.name + " · " + fmt(it.kind === "audio" ? M.msgSidecarAudio : M.msgSidecarSub, { lang: langName(it.lang) });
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
      var bar = li.querySelector("progress");
      bar.value = it.status === "done" ? 100 : pct;
      bar.hidden = it.status === "skipped";
      bar.setAttribute("aria-label", it.name);
      if (it.status !== "uploading") delete rates[it.id];
      var moving = it.status === "uploading" || ((it.status === "paused" || it.status === "waiting" || it.status === "failed") && it.progress > 0);
      li.querySelector(".up-stats").textContent = moving ? progressText(it.progress, it.size, speed(it.id)) : "";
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
    });
    Object.keys(byId).forEach(function (id) { byId[id].remove(); });
    if (opts.sorted) { // the widget: what needs attention first, finished and skipped last
      var order = items.slice().sort(function (a, b) { return (RANK[a.status] || 9) - (RANK[b.status] || 9); });
      var rows = {};
      Array.prototype.forEach.call(list.children, function (li) { rows[li.dataset.id] = li; });
      order.forEach(function (it, i) { if (list.children[i] !== rows[it.id]) list.insertBefore(rows[it.id], list.children[i] || null); });
    }
  }
  var RANK = { uploading: 1, creating: 1, failed: 2, duplicate: 2, paused: 3, waiting: 3, queued: 4, matched: 4, done: 5, skipped: 6 };

  // stats over the queue (skipped items do not count).
  function stats() {
    var s = { done: 0, total: 0, skipped: 0, failed: 0, waiting: 0, active: active(), bytes: 0, sent: 0, bps: 0, pending: pending() };
    items.forEach(function (it) {
      if (it.status === "skipped") { s.skipped++; return; }
      s.total++; s.bytes += it.size; s.sent += it.status === "done" ? it.size : it.progress;
      s.bps += speed(it.id);
      if (it.status === "done") s.done++;
      if (it.status === "failed") s.failed++;
      if (it.status === "waiting") s.waiting++;
    });
    s.pct = s.bytes ? Math.floor((s.sent / s.bytes) * 100) : 0;
    return s;
  }

  var TITLE_PREFIX = /^\d{1,3}% · /;
  var baseTitle = document.title;
  document.addEventListener("htmx:afterSettle", function () { baseTitle = document.title.replace(TITLE_PREFIX, ""); render(); });

  function render() {
    var s = stats();
    // Visible while something is running, paused, failed or waiting for its file; hidden a few
    // seconds after everything finished.
    if (s.pending > 0 || halted) {
      if (hideTimer) { clearTimeout(hideTimer); hideTimer = null; }
      shown = true;
    } else if (shown && !hideTimer) {
      hideTimer = setTimeout(function () { hideTimer = null; shown = false; render(); }, HIDE_AFTER_MS);
    }
    W.hidden = !shown;
    W.dataset.mode = mode;
    W.dataset.state = JSON.stringify({ done: s.done, total: s.total, skipped: s.skipped, failed: s.failed, waiting: s.waiting, active: s.active, halted: !!halted });
    W.querySelector(".upw-count").textContent = s.total ? fmt(M.msgCount, { done: s.done, total: s.total, pct: s.pct }) : M.msgAllDone;
    var sub = "";
    if (s.active && s.bps > 0) sub = humanBytes(s.bps) + "/s · " + fmt(M.msgEta, { eta: clock((s.bytes - s.sent) / s.bps) });
    else if (s.active) sub = M.msgStalled;
    else if (s.pending === 0 && s.total) sub = M.msgAllDone;
    else if (halted) sub = M.msgStPaused;
    else if (s.failed) sub = s.failed + " × " + M.msgStFailed;
    else if (s.waiting) sub = M.msgStWaiting;
    else if (items.some(function (it) { return it.status === "paused"; })) sub = M.msgStPaused;
    W.querySelector(".upw-sub").textContent = sub;
    var fg = W.querySelector(".upw-ring-fg");
    if (fg) fg.style.strokeDashoffset = String(100 - s.pct);
    W.classList.toggle("upw-has-error", !!(s.failed || halted));
    // notice: interrupted by a reload / session ended / uploads revoked
    var notice = W.querySelector("[data-upw-notice]");
    var text = "";
    if (halted) text = halted;
    else if (s.waiting > 0) text = fmt(M.msgInterrupted, { n: s.waiting });
    if (unmatched > 0) text += (text ? " " : "") + fmt(M.msgNotInQueue, { n: unmatched });
    notice.hidden = !text;
    W.querySelector("[data-upw-notice-text]").textContent = text;
    W.querySelector("[data-upw-signin]").hidden = !halted;
    W.querySelector('[data-upw="pick-files"]').hidden = !!halted || s.waiting === 0;
    W.querySelector('[data-upw="pick-folder"]').hidden = !!halted || s.waiting === 0;
    var signin = W.querySelector("[data-upw-signin]");
    signin.setAttribute("href", "/admin/login?next=" + encodeURIComponent(location.pathname + location.search));
    var last = items.filter(function (it) { return !it.kind; }).pop();
    var folderLink = W.querySelector("[data-upw-folder]");
    folderLink.hidden = !last;
    if (last) folderLink.setAttribute("href", folderURL(last));
    W.querySelector("[data-upw-summary]").textContent = fmt(M.msgSummary, { done: s.done, total: s.total, skipped: s.skipped, failed: s.failed });
    if (mode === "expanded") renderList(W.querySelector("[data-upw-list]"), { sorted: true });
    document.title = s.active && s.bytes ? s.pct + "% · " + baseTitle : baseTitle;
    subs = subs.filter(function (fn) { return fn(s) !== false; });
  }

  // Speed and time left change while no progress event arrives (a stalled connection).
  setInterval(function () { if (active() > 0) scheduleRender(); }, 1000);

  // A full page load (reload, sign-out, language switch, closing the tab) ends the uploads of
  // this tab: ask first. Boosted navigation keeps them running and never gets here.
  var leaving = false;
  window.addEventListener("beforeunload", function (e) {
    if (active() > 0 && !leaving) { e.preventDefault(); e.returnValue = ""; }
  });
  // Signing out stops the uploads (the server revokes their tokens): say so before.
  document.addEventListener("submit", function (e) {
    if (!e.target.matches("form[data-logout]")) return;
    var n = active() + items.filter(function (it) { return it.status === "queued" || it.status === "matched"; }).length;
    if (n > 0 && !window.confirm(fmt(M.msgLogoutConfirm, { n: n }))) { e.preventDefault(); return; }
    leaving = true;
  });

  window.uploadManager = {
    add: add, addTrack: addTrack, renderList: renderList, stats: stats, isSidecarName: isSidecarName,
    item: function (id) { return find(id); },
    // subscribe calls fn(stats) after every render until it returns false.
    subscribe: function (fn) { subs.push(fn); fn(stats()); },
    langs: loadLangs
  };
  setMode(mode);
  render();
})();
