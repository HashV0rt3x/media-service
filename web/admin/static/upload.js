/* Drag-and-drop resumable upload with tus-js-client. The page asks the admin API for a
   per-video upload token (CSRF-protected POST), then uploads straight to /v1/uploads/.
   Interrupted uploads resume when the same file is chosen again (state in localStorage). */
(function () {
  "use strict";
  var form = document.getElementById("upload-form");
  var zone = document.getElementById("dropzone");
  var input = document.getElementById("file-input");
  var list = document.getElementById("uploads");
  if (!form || !zone || !window.tus) return;
  var csrf = document.querySelector('meta[name="csrf-token"]').getAttribute("content");
  var msg = form.dataset;
  var STATE_TTL = 23 * 3600 * 1000; // upload tokens live 24 h

  function fingerprint(file, tenant) {
    return ["admin-upload", tenant, file.name, file.size, file.lastModified].join(":");
  }
  function loadState(key) {
    try {
      var s = JSON.parse(localStorage.getItem(key) || "null");
      if (s && Date.now() - s.created < STATE_TTL) return s;
    } catch (e) { /* ignore */ }
    return null;
  }
  function saveState(key, s) { try { localStorage.setItem(key, JSON.stringify(s)); } catch (e) { /* ignore */ } }
  function dropState(key) { try { localStorage.removeItem(key); } catch (e) { /* ignore */ } }

  function row(file) {
    var li = document.createElement("li");
    var head = document.createElement("div");
    head.className = "up-head";
    var name = document.createElement("strong");
    name.textContent = file.name;
    var status = document.createElement("span");
    status.className = "muted";
    head.appendChild(name);
    head.appendChild(status);
    var bar = document.createElement("progress");
    bar.max = 100;
    bar.value = 0;
    li.appendChild(head);
    li.appendChild(bar);
    list.prepend(li);
    return { li: li, status: status, bar: bar };
  }

  function createVideo(file, tenant, title) {
    var body = new URLSearchParams();
    body.set("tenant_id", tenant);
    body.set("title", title || file.name.replace(/\.[^.]+$/, ""));
    body.set("size", String(file.size));
    return fetch("/admin/upload/create", {
      method: "POST", credentials: "same-origin",
      headers: { "X-CSRF-Token": csrf, "Content-Type": "application/x-www-form-urlencoded" },
      body: body
    }).then(function (r) {
      return r.json().then(function (j) {
        if (!r.ok) throw new Error(j.error || ("HTTP " + r.status));
        return j;
      });
    });
  }

  function start(file) {
    var tenant = form.elements.tenant_id.value;
    var title = form.elements.title.value.trim();
    var ui = row(file);
    var key = fingerprint(file, tenant);
    var prev = loadState(key);
    var ready = prev ? Promise.resolve(prev) : createVideo(file, tenant, title).then(function (j) {
      var s = { video_id: j.video_id, token: j.upload_token, endpoint: j.upload_url, video_url: j.video_url, created: Date.now() };
      saveState(key, s);
      return s;
    });
    ui.status.textContent = prev ? msg.msgResuming : msg.msgUploading;
    ready.then(function (s) {
      var upload = new window.tus.Upload(file, {
        endpoint: s.endpoint,
        headers: { Authorization: "Bearer " + s.token },
        metadata: { video_id: s.video_id, filename: file.name },
        chunkSize: 32 * 1024 * 1024,
        retryDelays: [0, 1000, 3000, 5000, 10000, 20000],
        storeFingerprintForResuming: true,
        removeFingerprintOnSuccess: true,
        fingerprint: function () { return Promise.resolve(key); },
        onProgress: function (sent, total) {
          var p = Math.floor((sent / total) * 100);
          ui.bar.value = p;
          ui.status.textContent = p + "%";
        },
        onError: function (err) {
          ui.status.textContent = msg.msgError + ": " + (err && err.message ? err.message.split("\n")[0] : err);
          ui.li.dataset.result = "error";
        },
        onSuccess: function () {
          dropState(key);
          ui.bar.value = 100;
          ui.status.textContent = msg.msgDone + " ";
          var a = document.createElement("a");
          a.href = s.video_url;
          a.textContent = msg.msgOpen;
          ui.status.appendChild(a);
          ui.li.dataset.result = "ok";
          ui.li.dataset.videoId = s.video_id;
        }
      });
      upload.findPreviousUploads().then(function (found) {
        if (found.length) upload.resumeFromPreviousUpload(found[0]);
        upload.start();
      });
    }).catch(function (err) {
      ui.status.textContent = msg.msgError + ": " + err.message;
      ui.li.dataset.result = "error";
    });
  }

  zone.addEventListener("click", function () { input.click(); });
  zone.addEventListener("keydown", function (e) { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); input.click(); } });
  input.addEventListener("change", function () { Array.prototype.forEach.call(input.files, start); input.value = ""; });
  ["dragenter", "dragover"].forEach(function (ev) {
    zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.add("over"); });
  });
  ["dragleave", "drop"].forEach(function (ev) {
    zone.addEventListener(ev, function (e) { e.preventDefault(); zone.classList.remove("over"); });
  });
  zone.addEventListener("drop", function (e) {
    Array.prototype.forEach.call(e.dataTransfer.files, start);
  });
})();
