/* Video page, "Languages & subtitles": upload an extra audio language.
   The duration is checked in the browser first (the server checks it again with ffprobe). The
   upload itself is handed to the global upload manager (uploader.js), so it keeps running when
   the user leaves the page; this form only shows its progress while it is on screen. */
(function () {
  "use strict";
  var csrf = (document.querySelector("meta[name=csrf-token]") || {}).content || "";

  function fmt(s, a, b) { return s.replace("%s", a).replace("%s", b).replace("%%", "%"); }
  function secs(x) { return (Math.round(x * 10) / 10).toFixed(1) + " s"; }

  // Resolves with the media duration in seconds, or NaN when the browser cannot tell.
  function duration(file) {
    return new Promise(function (resolve) {
      var url = URL.createObjectURL(file);
      var el = document.createElement(/^video\//.test(file.type) ? "video" : "audio");
      var done = function (d) { URL.revokeObjectURL(url); el.removeAttribute("src"); resolve(d); };
      var timer = setTimeout(function () { done(NaN); }, 8000);
      el.preload = "metadata";
      el.addEventListener("loadedmetadata", function () { clearTimeout(timer); done(el.duration); });
      el.addEventListener("error", function () { clearTimeout(timer); done(NaN); });
      el.src = url;
    });
  }

  document.addEventListener("submit", function (e) {
    var form = e.target.closest("#audio-form");
    if (!form) return;
    e.preventDefault();
    var UM = window.uploadManager;
    var D = form.dataset;
    var status = document.getElementById("audio-status");
    var bar = document.getElementById("audio-progress");
    var button = form.querySelector("button[type=submit]");
    var say = function (text, isError) { status.textContent = text; status.classList.toggle("reason", !!isError); };
    var file = form.elements.file.files[0];
    if (!file || !form.elements.language.value) { form.reportValidity(); return; }
    if (!UM) { say(D.msgError, true); return; }
    button.disabled = true;
    say("");
    var videoDur = parseFloat(D.duration) || 0;
    duration(file).then(function (d) {
      if (videoDur > 0 && isFinite(d) && Math.abs(d - videoDur) > 1) {
        throw new Error(fmt(D.msgMismatch, secs(d), secs(videoDur)));
      }
      return fetch(form.getAttribute("action"), {
        method: "POST", credentials: "same-origin",
        headers: { "Content-Type": "application/json", "Accept": "application/json", "X-CSRF-Token": csrf },
        body: JSON.stringify({ language: form.elements.language.value, label: form.elements.label.value.trim(),
          size_bytes: file.size, default: form.elements["default"].checked })
      });
    }).then(function (r) {
      return r.json().catch(function () { return {}; }).then(function (res) {
        if (r.status !== 201) throw new Error(res.error || D.msgError);
        return res;
      });
    }).then(function (res) {
      bar.hidden = false;
      var id = UM.addTrack(file, { videoId: D.video, trackId: res.track.id, token: res.token, lang: res.track.language });
      UM.subscribe(function () {
        if (!document.body.contains(form)) return false; // left the page: the widget shows it
        var it = UM.item(id);
        if (!it) return false;
        var pct = it.size ? Math.floor(it.progress * 100 / it.size) : 0;
        bar.value = it.status === "done" ? 100 : pct;
        if (it.status === "done") {
          form.dataset.state = "uploaded";
          say(D.msgDone);
          setTimeout(function () { if (document.body.contains(form)) window.htmx.ajax("GET", location.pathname + "?tab=tracks", { target: "body", source: document.body }); }, 4000);
          return false;
        }
        if (it.status === "failed" || it.status === "paused") {
          form.dataset.state = "error";
          say(it.error || D.msgError, true);
          button.disabled = false;
          return it.status === "paused"; // a paused upload may continue
        }
        say(fmt(D.msgUploading, String(pct)));
        return true;
      });
    }).catch(function (err) {
      form.dataset.state = "error";
      say(err && err.message ? err.message.split("\n")[0] : D.msgError, true);
      button.disabled = false;
      bar.hidden = true;
    });
  });
})();
