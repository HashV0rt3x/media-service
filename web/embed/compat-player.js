/* media-service compatibility player page (Phase 14). Runs inside the player iframe on the
   compatibility player host, after player.js. It applies the documented embed query parameters
   (docs/kinescope-compat/contract.md §12.2) and, when the page was loaded with enableIframeApi,
   answers the IFrame API script (iframe-api.js) over postMessage.

   Message protocol (ours, versioned; the original protocol is not documented):
     parent → player  {ms: "msapi", v: 1, id: <player id>, call: <n>, method: <name>, args: [...]}
     player → parent  {ms: "msapi", v: 1, id, call, result} | {ms, v, id, call, error: <message>}
     player → parent  {ms: "msapi", v: 1, id, event: <EventName>, data: {...}}
   Only the parent window is listened to, and only origins the video may be shown on (the
   server passes them in data-compat) are answered. */
(function () {
  "use strict";
  var root = document.getElementById("player");
  var video = root && root.querySelector("video");
  if (!root || !video || !window.MSPlayer) return;
  var c = {};
  try { c = JSON.parse(root.getAttribute("data-compat") || "{}"); } catch (e) { c = {}; }
  var hls = function () { return window.MSPlayer.hls && window.MSPlayer.hls(); };

  // ---- query parameters ------------------------------------------------------------------
  var bg = !!c.background;
  if (c.muted || bg) video.muted = true;
  if (c.loop || bg) video.loop = true;
  if (c.controls === false || bg) video.controls = false;
  if (c.playsinline === false) { video.removeAttribute("playsinline"); video.removeAttribute("webkit-playsinline"); }
  if (c.preload === false) video.preload = "none";
  if (c.preload === true) video.preload = "auto";
  if (c.title && !bg) { var tb = document.getElementById("title"); if (tb) tb.hidden = false; }
  if (bg || c.controls === false) { var fsb = document.getElementById("fs"); if (fsb) fsb.style.display = "none"; }

  // Fragment (seek + duration): playback starts at `seek`, ends after `duration`, and seeking
  // is kept inside the fragment. `t` is only a start position.
  var fragStart = c.seek > 0 ? c.seek : 0;
  var fragEnd = c.duration > 0 ? fragStart + c.duration : null;
  var startAt = c.seek > 0 ? c.seek : (c.t > 0 ? c.t : 0);
  var started = false;
  video.addEventListener("loadedmetadata", function () {
    if (!started && startAt > 0 && startAt < (video.duration || Infinity)) video.currentTime = startAt;
    started = true;
  });
  var clamping = false;
  video.addEventListener("seeking", function () {
    if (clamping) return;
    var t = video.currentTime;
    var lo = fragStart, hi = fragEnd !== null ? fragEnd : Infinity;
    if (t < lo || t > hi) { clamping = true; video.currentTime = Math.min(Math.max(t, lo), hi); clamping = false; }
  });
  var fragEnded = false;
  video.addEventListener("timeupdate", function () {
    if (fragEnd !== null && video.currentTime >= fragEnd) {
      if (video.loop) { video.currentTime = fragStart; return; }
      if (!video.paused) video.pause();
      if (!fragEnded) { fragEnded = true; emit("Ended", {}); }
    } else {
      fragEnded = false;
    }
  });

  // Quality: "auto" or a height ("720").
  var heightOf = function (lv) { return lv && lv.height; };
  var applyQuality = function (q) {
    var h = hls();
    if (!h || !h.levels) return false;
    if (q === "auto" || q === undefined || q === null) { h.currentLevel = -1; return true; }
    for (var i = 0; i < h.levels.length; i++) {
      if (String(heightOf(h.levels[i])) === String(q).replace(/p$/, "")) { h.currentLevel = i; return true; }
    }
    return false;
  };
  if (hls()) {
    hls().on(window.Hls.Events.MANIFEST_PARSED, function () {
      if (c.quality && c.quality !== "auto") applyQuality(c.quality);
      if (c.audiotrack && window.MSPlayer.tracks) window.MSPlayer.tracks.setAudio(String(c.audiotrack));
      if (c.texttrack && window.MSPlayer.tracks) {
        var want = c.texttrack === true ? (navigator.language || "").split("-")[0] : String(c.texttrack);
        window.MSPlayer.tracks.setSubtitles(want);
      }
    });
    hls().on(window.Hls.Events.LEVEL_SWITCHED, function (_e, d) {
      var lv = hls().levels[d.level];
      emit("QualityChanged", { quality: hls().autoLevelEnabled ? "auto" : String(heightOf(lv) || "auto") });
    });
  }

  if (c.autoplay || bg) {
    var tryPlay = function () {
      var p = video.play();
      if (p && p.catch) p.catch(function () { video.muted = true; video.play().catch(function () { /* user gesture needed */ }); });
    };
    if (video.readyState >= 1) tryPlay(); else video.addEventListener("loadedmetadata", tryPlay, { once: true });
  }
  if (c.autopause !== false) {
    // pause when another player of this page starts (same-origin players share this channel)
    var bc = null;
    try { bc = new BroadcastChannel("ms-compat-autopause"); } catch (e) { bc = null; }
    if (bc) {
      video.addEventListener("play", function () { bc.postMessage({ video: c.videoId, at: Date.now() }); });
      bc.onmessage = function () { if (!video.paused) video.pause(); };
    }
  }

  // ---- IFrame API channel --------------------------------------------------------------
  var parentOrigin = null;
  var playerID = null;
  function hostAllowed(origin) {
    if (c.origins === "*") return true;
    var host;
    try { host = new URL(origin).host; } catch (e) { return false; }
    var list = c.origins || [];
    for (var i = 0; i < list.length; i++) {
      var d = String(list[i]).toLowerCase(), h = host.toLowerCase();
      if (d.indexOf("*.") === 0) {
        var base = d.slice(2);
        var name = h.split(":")[0];
        if (name.length > base.length && name.slice(-base.length - 1) === "." + base) return true;
      } else if (h === d || (d.indexOf(":") < 0 && h.split(":")[0] === d)) {
        return true;
      }
    }
    return false;
  }
  function post(msg) {
    if (!parentOrigin || window.parent === window) return;
    msg.ms = "msapi"; msg.v = 1; msg.id = playerID;
    try { window.parent.postMessage(msg, parentOrigin); } catch (e) { /* closed */ }
  }
  function emit(event, data) { post({ event: event, data: data || {} }); }

  var qualityList = function () {
    var h = hls();
    var out = ["auto"];
    if (h && h.levels) h.levels.forEach(function (lv) { if (lv.height) out.push(String(lv.height)); });
    return out;
  };
  var methods = {
    play: function () { return video.play(); },
    pause: function () { video.pause(); },
    stop: function () { video.pause(); video.currentTime = fragStart; },
    seekTo: function (t) { video.currentTime = Number(t) || 0; },
    isPaused: function () { return video.paused; },
    isEnded: function () { return video.ended || fragEnded; },
    getCurrentTime: function () { return video.currentTime; },
    getDuration: function () { return fragEnd !== null ? Math.min(fragEnd, video.duration || fragEnd) : (video.duration || 0); },
    getPlaybackRate: function () { return video.playbackRate; },
    setPlaybackRate: function (r) { video.playbackRate = Number(r) || 1; },
    mute: function () { video.muted = true; },
    unmute: function () { video.muted = false; },
    isMuted: function () { return video.muted; },
    getVolume: function () { return video.volume; },
    setVolume: function (v) { video.volume = Math.min(Math.max(Number(v) || 0, 0), 1); },
    getVideoQualityList: function () { return qualityList(); },
    getVideoQuality: function () {
      var h = hls();
      if (!h || h.autoLevelEnabled || h.currentLevel < 0) return "auto";
      return String(heightOf(h.levels[h.currentLevel]) || "auto");
    },
    setVideoQuality: function (q) { if (!applyQuality(q)) throw new Error("unknown quality " + q); },
    enableTextTrack: function (lang) { if (window.MSPlayer.tracks) window.MSPlayer.tracks.setSubtitles(String(lang)); },
    disableTextTrack: function () { if (window.MSPlayer.tracks) window.MSPlayer.tracks.setSubtitles("off"); },
    isFullscreen: function () { return window.MSPlayer.fullscreen ? window.MSPlayer.fullscreen.active() : false; },
    setFullscreen: function (on) { if (window.MSPlayer.fullscreen) window.MSPlayer.fullscreen.set(!!on); },
    isPip: function () { return false; },
    setPip: function () { throw new Error("picture-in-picture is not available in this player"); },
    getPlaylistItem: function () { return { id: c.videoId }; },
    switchTo: function () { throw new Error("playlists are not supported"); },
    next: function () { return undefined; },
    previous: function () { return undefined; },
    closeCTA: function () { return undefined; },
    setPlaylistItemOptions: function () { return undefined; },
    setOptions: function (opts) {
      var w = opts && opts.ui && opts.ui.watermark;
      var el = root.querySelector(".watermark");
      if (w && typeof w.text === "string" && el) el.textContent = w.text.slice(0, 100);
    }
  };

  window.addEventListener("message", function (e) {
    if (e.source !== window.parent || window.parent === window) return;
    var m = e.data;
    if (!m || m.ms !== "msapi" || m.v !== 1 || typeof m.method !== "string") return;
    if (!c.api || !hostAllowed(e.origin)) return;
    if (m.method === "hello") {
      parentOrigin = e.origin;
      playerID = String(m.id || "");
      post({ call: m.call, result: { videoId: c.videoId } });
      emit("Ready", {});
      if (video.readyState >= 1) emit("Loaded", loadedData());
      return;
    }
    if (e.origin !== parentOrigin) return;
    var fn = Object.prototype.hasOwnProperty.call(methods, m.method) ? methods[m.method] : null;
    if (!fn) { post({ call: m.call, error: "unknown method " + m.method }); return; }
    Promise.resolve().then(function () { return fn.apply(null, Array.isArray(m.args) ? m.args : []); })
      .then(function (r) { post({ call: m.call, result: r === undefined ? null : r }); },
            function (err) { post({ call: m.call, error: String((err && err.message) || err) }); });
  });

  var loadedData = function () {
    return { currentTime: video.currentTime, duration: methods.getDuration(), quality: methods.getVideoQuality(),
      audioTrack: (window.MSPlayer.tracks && window.MSPlayer.tracks.audio().current) || null };
  };
  var forward = {
    loadedmetadata: function () { emit("Loaded", loadedData()); emit("SizeChanged", { width: video.videoWidth, height: video.videoHeight }); },
    play: function () { emit("Play", {}); },
    playing: function () { emit("Playing", {}); },
    pause: function () { emit("Pause", {}); },
    ended: function () { emit("Ended", {}); },
    timeupdate: function () {
      var d = methods.getDuration();
      emit("TimeUpdate", { currentTime: video.currentTime, percent: d ? Math.min(100, video.currentTime / d * 100) : 0 });
    },
    waiting: function () { emit("Waiting", {}); },
    progress: function () {
      var b = video.buffered;
      emit("Progress", { bufferedTime: b && b.length ? b.end(b.length - 1) : 0 });
    },
    durationchange: function () { emit("DurationChange", { duration: methods.getDuration() }); },
    volumechange: function () { emit("VolumeChange", { volume: video.volume, muted: video.muted }); },
    ratechange: function () { emit("PlaybackRateChange", { playbackRate: video.playbackRate }); },
    seeked: function () { emit("Seeked", {}); },
    resize: function () { emit("SizeChanged", { width: video.videoWidth, height: video.videoHeight }); },
    error: function () { emit("Error", { error: { code: video.error ? video.error.code : 0, message: "playback error" } }); }
  };
  Object.keys(forward).forEach(function (k) { video.addEventListener(k, forward[k]); });
  root.addEventListener("ms-fullscreen", function (e) {
    emit("FullscreenChange", { isFullscreen: !!(e.detail && e.detail.active), type: (e.detail && e.detail.type) || "video" });
  });
})();
