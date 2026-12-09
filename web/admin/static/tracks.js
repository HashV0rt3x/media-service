/* Video page, "Languages & subtitles": upload an extra audio language with tus.
   The duration is checked in the browser first (the server checks it again with ffprobe). */
(function () {
  "use strict";
  var form = document.getElementById("audio-form");
  if (!form || !window.tus || !window.tusSafe) return;
  var D = form.dataset;
  var status = document.getElementById("audio-status");
  var bar = document.getElementById("audio-progress");
  var button = form.querySelector("button[type=submit]");
  var csrf = (document.querySelector("meta[name=csrf-token]") || {}).content || "";

  function say(text, isError) {
    status.textContent = text;
    status.classList.toggle("reason", !!isError);
  }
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

  form.addEventListener("submit", function (e) {
    e.preventDefault();
    var file = form.elements.file.files[0];
    if (!file || !form.elements.language.value) { form.reportValidity(); return; }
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
      return r.json().catch(function () { return {}; }).then(function (body) {
        if (r.status !== 201) throw new Error(body.error || D.msgError);
        return body;
      });
    }).then(function (res) {
      bar.hidden = false;
      return new Promise(function (resolve, reject) {
        // chunked, retried from the server's offset, one PATCH at a time (tus-safe.js)
        window.tusSafe.run(res.track.id, function (done) {
          var up = new window.tus.Upload(file, window.tusSafe.options({
            endpoint: res.endpoint,
            headers: { Authorization: "Bearer " + res.token },
            metadata: { track_id: res.track.id, filename: file.name },
            storeFingerprintForResuming: false,
            onProgress: function (sent, total) {
              var pct = total ? Math.floor(sent * 100 / total) : 0;
              bar.value = pct;
              say(fmt(D.msgUploading, String(pct)));
            },
            onError: function (err) { done(); reject(err); },
            onSuccess: function () { done(); resolve(); }
          }));
          up.start();
          return up;
        }, function () { reject(new Error(D.msgError)); });
      });
    }).then(function () {
      form.dataset.state = "uploaded";
      say(D.msgDone);
      setTimeout(function () { location.href = location.pathname + "?tab=tracks"; }, 4000);
    }).catch(function (err) {
      form.dataset.state = "error";
      say(err && err.message ? err.message.split("\n")[0] : D.msgError, true);
      button.disabled = false;
      bar.hidden = true;
    });
  });
})();
