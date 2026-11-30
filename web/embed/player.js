/* media-service embed player: hls.js (or native HLS on Safari/iOS) + moving viewer watermark.
   Configuration comes from data-* attributes (no inline script; strict CSP). */
(function () {
  "use strict";
  var root = document.getElementById("player");
  var video = root.querySelector("video");
  var msg = document.getElementById("msg");
  var fsBtn = document.getElementById("fs");
  var cfg = root.dataset;

  function showMessage(text) {
    msg.textContent = text;
    msg.hidden = false;
  }

  if (cfg.poster) video.poster = cfg.poster;
  video.addEventListener("contextmenu", function (e) { e.preventDefault(); });

  // ---- playback -----------------------------------------------------------------------
  var hls = null;
  function attach() {
    if (window.Hls && window.Hls.isSupported()) {
      hls = new window.Hls({ capLevelToPlayerSize: true, maxBufferLength: 30, backBufferLength: 60 });
      hls.on(window.Hls.Events.ERROR, function (_evt, data) {
        if (window.MSPlayerHooks && window.MSPlayerHooks.onError) window.MSPlayerHooks.onError(data);
        if (!data.fatal) return;
        var code = data.response && data.response.code;
        if (code === 403 || code === 410) {
          showMessage("This playback link has expired. Please reload the page.");
          hls.destroy();
          return;
        }
        if (data.type === window.Hls.ErrorTypes.NETWORK_ERROR) {
          hls.startLoad();
        } else if (data.type === window.Hls.ErrorTypes.MEDIA_ERROR) {
          hls.recoverMediaError();
        } else {
          showMessage("This video cannot be played.");
          hls.destroy();
        }
      });
      hls.loadSource(cfg.src);
      hls.attachMedia(video);
      return;
    }
    if (video.canPlayType("application/vnd.apple.mpegurl")) {
      video.src = cfg.src; // Safari / iOS native HLS
      video.addEventListener("error", function () {
        showMessage("This video cannot be played (the link may have expired). Please reload the page.");
      });
      return;
    }
    showMessage("Your browser cannot play this video.");
  }
  attach();
  window.MSPlayer = { video: video, hls: function () { return hls; } };

  // ---- moving watermark ---------------------------------------------------------------
  if (cfg.viewer) {
    var wm = document.createElement("div");
    wm.className = "wm";
    wm.setAttribute("aria-hidden", "true");
    wm.textContent = cfg.viewer;
    var place = function () {
      wm.style.top = (4 + Math.random() * 82).toFixed(1) + "%";
      wm.style.left = (3 + Math.random() * 70).toFixed(1) + "%";
    };
    var ensure = function () {
      if (!wm.isConnected) root.appendChild(wm);
      if (wm.textContent !== cfg.viewer) wm.textContent = cfg.viewer;
      wm.removeAttribute("hidden");
      wm.style.display = "";
      wm.style.visibility = "";
      wm.style.opacity = "";
    };
    root.appendChild(wm);
    place();
    // Re-attach if someone removes or hides it via devtools (a deterrent, not DRM).
    new MutationObserver(ensure).observe(root, { childList: true, subtree: true, attributes: true, characterData: true });
    var move = function () {
      ensure();
      place();
      setTimeout(move, 6000 + Math.random() * 6000);
    };
    setTimeout(move, 6000 + Math.random() * 6000);
  }

  // ---- full screen on the wrapper so the watermark stays visible ------------------------
  var requestFS = root.requestFullscreen || root.webkitRequestFullscreen;
  var exitFS = document.exitFullscreen || document.webkitExitFullscreen;
  var fsElement = function () { return document.fullscreenElement || document.webkitFullscreenElement; };
  if (requestFS) {
    fsBtn.hidden = false;
    var toggle = function () {
      if (fsElement()) exitFS.call(document);
      else requestFS.call(root);
    };
    fsBtn.addEventListener("click", toggle);
    video.addEventListener("dblclick", toggle);
  }
})();
