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

  // ---- QoE beacons ----------------------------------------------------------------------
  // Deltas are sent every 30 s and when the page is hidden; the server only adds them up.
  var qoe = { playAt: null, started: false, startupMs: null, startupSent: false, watch: 0,
              rebuffer: 0, rebufferCount: 0, bytes: 0, errors: [], stallAt: null, tickAt: null };
  window.MSPlayer.qoe = qoe;
  video.addEventListener("play", function () {
    if (!qoe.started && qoe.playAt === null) qoe.playAt = performance.now();
  });
  video.addEventListener("playing", function () {
    var now = performance.now();
    if (!qoe.started && qoe.playAt !== null) {
      qoe.started = true;
      qoe.startupMs = now - qoe.playAt;
    }
    if (qoe.stallAt !== null) {
      qoe.rebuffer += (now - qoe.stallAt) / 1000;
      qoe.stallAt = null;
    }
  });
  video.addEventListener("waiting", function () {
    // Stalls caused by seeking, or while the tab is in the background (browsers throttle
    // hidden tabs), are not rebuffering.
    if (qoe.started && qoe.stallAt === null && !video.seeking && document.visibilityState !== "hidden") {
      qoe.stallAt = performance.now();
      qoe.rebufferCount++;
    }
  });
  video.addEventListener("seeked", function () {
    if (qoe.stallAt !== null && video.seeking === false) qoe.stallAt = null;
  });
  video.addEventListener("error", function () { qoe.errors.push({ type: "videoElement", fatal: true }); });
  if (hls) {
    hls.on(window.Hls.Events.FRAG_LOADED, function (_e, data) {
      var st = data.frag && data.frag.stats;
      if (st) qoe.bytes += st.total || st.loaded || 0;
    });
    hls.on(window.Hls.Events.ERROR, function (_e, data) {
      if (qoe.errors.length < 20) qoe.errors.push({ type: data.type || "otherError", details: data.details || "", fatal: !!data.fatal });
    });
  }
  setInterval(function () {
    var now = performance.now();
    var playing = !video.paused && !video.ended && qoe.stallAt === null && video.readyState >= 3;
    if (playing && qoe.tickAt !== null) qoe.watch += Math.min((now - qoe.tickAt) / 1000, 2);
    qoe.tickAt = now;
  }, 1000);
  var sendQoE = function (final) {
    if (!cfg.qoe || !cfg.token || !navigator.sendBeacon) return;
    if (qoe.stallAt !== null) { // account for an ongoing stall up to now
      var now = performance.now();
      qoe.rebuffer += (now - qoe.stallAt) / 1000;
      qoe.stallAt = now;
    }
    var p = { token: cfg.token, watch_s: qoe.watch, rebuffer_s: qoe.rebuffer, rebuffer_count: qoe.rebufferCount,
              bytes: qoe.bytes, height: video.videoHeight || 0, errors: qoe.errors, final: !!final };
    if (qoe.startupMs !== null && !qoe.startupSent) p.startup_ms = qoe.startupMs;
    if (!p.startup_ms && !p.watch_s && !p.rebuffer_s && !p.bytes && !p.errors.length) return;
    if (navigator.sendBeacon(cfg.qoe, new Blob([JSON.stringify(p)], { type: "text/plain" }))) {
      if (p.startup_ms) qoe.startupSent = true;
      qoe.watch = 0; qoe.rebuffer = 0; qoe.rebufferCount = 0; qoe.bytes = 0; qoe.errors = [];
    }
  };
  window.MSPlayer.flushQoE = function () { sendQoE(false); };
  setInterval(function () { sendQoE(false); }, 30000);
  document.addEventListener("visibilitychange", function () {
    if (document.visibilityState === "hidden") {
      sendQoE(true);
      qoe.stallAt = null; // don't count background time as a stall
    }
  });
  window.addEventListener("pagehide", function () { sendQoE(true); });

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

  // ---- full screen that keeps the watermark visible --------------------------------------
  // Desktop/Android: the Fullscreen API on the wrapper (video + watermark).
  // iPhone: Safari only supports native *video* fullscreen, which would hide the watermark, so
  // we use a CSS "pseudo fullscreen" container instead and tell the parent page (embed-sdk.js)
  // to expand the iframe. Native fullscreen attempts on iOS are intercepted and redirected.
  var ua = navigator.userAgent || "";
  var isIPhone = /iPhone|iPod/.test(ua);
  var requestFS = root.requestFullscreen || root.webkitRequestFullscreen;
  var exitFS = document.exitFullscreen || document.webkitExitFullscreen;
  var fsEnabled = document.fullscreenEnabled || document.webkitFullscreenEnabled;
  var useNativeFS = !!requestFS && !!fsEnabled && !isIPhone;
  var fsElement = function () { return document.fullscreenElement || document.webkitFullscreenElement; };

  var notifyParent = function (active) {
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: "media-service:fullscreen", active: active, videoId: cfg.video }, "*");
      }
    } catch (e) { /* ignore */ }
  };
  var setPseudo = function (on) {
    root.classList.toggle("pseudo-fs", on);
    document.documentElement.classList.toggle("pseudo-fs-active", on);
    fsBtn.setAttribute("aria-pressed", on ? "true" : "false");
    notifyParent(on);
  };
  var isPseudo = function () { return root.classList.contains("pseudo-fs"); };
  var toggle = function () {
    if (useNativeFS) {
      if (fsElement()) exitFS.call(document);
      else requestFS.call(root);
    } else {
      setPseudo(!isPseudo());
    }
  };
  fsBtn.hidden = false;
  fsBtn.addEventListener("click", toggle);
  video.addEventListener("dblclick", toggle);
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && isPseudo()) setPseudo(false);
  });
  // iOS: the native controls' fullscreen button would take the bare <video> fullscreen.
  video.addEventListener("webkitbeginfullscreen", function () {
    if (typeof video.webkitExitFullscreen === "function") {
      setTimeout(function () { try { video.webkitExitFullscreen(); } catch (e) { /* ignore */ } }, 0);
    }
    setPseudo(true);
  });
  window.MSPlayer.fullscreenMode = useNativeFS ? "native" : "pseudo";
  window.MSPlayer.toggleFullscreen = toggle;
})();
