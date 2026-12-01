/* IFrame API of the media-service compatibility player (Phase 14).
   Written from scratch to the public interface described in docs/kinescope-compat/contract.md
   §12.3: window.onKinescopeIframeAPIReady(playerFactory), playerFactory.create(elementId,
   options) → Promise<player>, player methods (all return Promises), player.Events and
   on/once/off, auto-connect with ?auto on this script and ?enableIframeApi on the iframes.
   The page talks to our player page with our own versioned postMessage protocol (see
   compat-player.js); messages are accepted only from the player iframe's own window and origin. */
(function () {
  "use strict";
  if (window.__msCompatIframeAPI) return;
  var API = {};
  window.__msCompatIframeAPI = API;

  var script = document.currentScript;
  var scriptURL = null;
  try { scriptURL = new URL(script && script.src ? script.src : location.href); } catch (e) { scriptURL = null; }
  var autoConnect = !!(scriptURL && scriptURL.searchParams.has("auto"));

  // ---- tiny event emitter -------------------------------------------------------------
  function Emitter(target) {
    var handlers = {};
    target.on = function (type, fn) { (handlers[type] = handlers[type] || []).push({ fn: fn, once: false }); return target; };
    target.once = function (type, fn) { (handlers[type] = handlers[type] || []).push({ fn: fn, once: true }); return target; };
    target.off = function (type, fn) {
      handlers[type] = (handlers[type] || []).filter(function (h) { return h.fn !== fn; });
      return target;
    };
    return function emit(type, data) {
      var list = (handlers[type] || []).slice();
      handlers[type] = (handlers[type] || []).filter(function (h) { return !h.once; });
      list.forEach(function (h) {
        try { h.fn.call(target, { type: type, data: data, target: target }); } catch (e) { setTimeout(function () { throw e; }); }
      });
    };
  }

  var PlayerEvents = {};
  ["Ready", "Loaded", "CurrentTrackChanged", "SizeChanged", "QualityChanged", "Play", "Playing", "Pause", "Ended",
    "TimeUpdate", "Waiting", "Progress", "DurationChange", "VolumeChange", "PlaybackRateChange", "Seeked",
    "SeekChapter", "FullscreenChange", "PipChange", "CallAction", "CallBookmark", "AdBreakStateChanged",
    "ControlBarVisibilityChanged", "Error", "Destroy"].forEach(function (n) { PlayerEvents[n] = n; });
  var FactoryEvents = { Created: "Created" };

  var METHODS = ["play", "pause", "stop", "seekTo", "isPaused", "isEnded", "getCurrentTime", "getDuration",
    "getPlaybackRate", "setPlaybackRate", "mute", "unmute", "isMuted", "getVolume", "setVolume",
    "getVideoQualityList", "getVideoQuality", "setVideoQuality", "enableTextTrack", "disableTextTrack",
    "isFullscreen", "setFullscreen", "isPip", "setPip", "getPlaylistItem", "switchTo", "next", "previous",
    "closeCTA", "setPlaylistItemOptions", "setOptions"];

  // ---- options → player page URL -----------------------------------------------------
  function bool(v) { return v ? "1" : "0"; }
  function videoIdFrom(u) {
    var parts = u.pathname.split("/").filter(Boolean);
    if (parts[0] === "embed") parts.shift();
    return parts[0] || "";
  }
  function embedURL(raw, o) {
    var u = new URL(raw, location.href);
    var id = videoIdFrom(u);
    if (!id) throw new Error("options.url must be a video link");
    var q = new URLSearchParams(u.search);
    var b = o.behavior || o.behaviour || {}, ui = o.ui || {}, st = o.settings || {};
    if (b.autoPlay !== undefined) q.set("autoplay", bool(b.autoPlay));
    if (b.muted !== undefined) q.set("muted", bool(b.muted));
    if (b.loop !== undefined) q.set("loop", bool(b.loop));
    if (b.playsInline !== undefined) q.set("playsinline", bool(b.playsInline));
    if (b.autoPause !== undefined) q.set("autopause", bool(b.autoPause));
    if (b.keyboard !== undefined) q.set("keyboard", bool(b.keyboard));
    if (b.preload !== undefined) q.set("preload", bool(b.preload && b.preload !== "none"));
    if (b.textTrack !== undefined) q.set("texttrack", b.textTrack === true ? "1" : b.textTrack === false ? "0" : String(b.textTrack));
    if (ui.controls !== undefined) q.set("controls", bool(ui.controls));
    if (ui.playbackRateButton !== undefined) q.set("speedbtn", bool(ui.playbackRateButton));
    if (ui.watermark && ui.watermark.text) q.set("watermark", String(ui.watermark.text));
    if (st.externalId) q.set("externalid", String(st.externalId));
    q.set("enableIframeApi", "1");
    return { src: u.origin + "/embed/" + encodeURIComponent(id) + "?" + q.toString(), origin: u.origin, videoId: id };
  }

  var instances = {}; // element id → player
  var seq = 0;
  var factoryEmit;

  // ---- one player ---------------------------------------------------------------------
  function Player(iframe, origin, elementId) {
    var self = this;
    var emit = Emitter(self);
    var pending = {};
    var calls = 0;
    var ready = false;
    var destroyed = false;
    var id = "msp" + (++seq) + "-" + Math.random().toString(36).slice(2, 8);
    self.Events = PlayerEvents;

    function send(method, args) {
      if (destroyed) return Promise.reject(new Error("player destroyed"));
      return new Promise(function (resolve, reject) {
        var call = ++calls;
        var timer = setTimeout(function () { delete pending[call]; reject(new Error(method + ": no answer from the player")); }, 10000);
        pending[call] = { resolve: resolve, reject: reject, timer: timer };
        try {
          iframe.contentWindow.postMessage({ ms: "msapi", v: 1, id: id, call: call, method: method, args: args || [] }, origin);
        } catch (e) {
          clearTimeout(timer);
          delete pending[call];
          reject(e);
        }
      });
    }
    function onMessage(e) {
      if (e.source !== iframe.contentWindow || e.origin !== origin) return;
      var m = e.data;
      if (!m || m.ms !== "msapi" || m.v !== 1 || m.id !== id) return;
      if (m.call && pending[m.call]) {
        var p = pending[m.call];
        delete pending[m.call];
        clearTimeout(p.timer);
        if (m.error !== undefined) p.reject(new Error(m.error)); else p.resolve(m.result);
        return;
      }
      if (typeof m.event === "string" && m.event !== "Ready") emit(m.event, m.data || {});
    }
    window.addEventListener("message", onMessage);

    METHODS.forEach(function (name) {
      self[name] = function () { return send(name, Array.prototype.slice.call(arguments)); };
    });
    self.destroy = function () {
      if (destroyed) return Promise.resolve();
      destroyed = true;
      window.removeEventListener("message", onMessage);
      Object.keys(pending).forEach(function (k) { clearTimeout(pending[k].timer); pending[k].reject(new Error("player destroyed")); });
      if (iframe.parentNode) iframe.parentNode.removeChild(iframe);
      delete instances[elementId];
      emit(PlayerEvents.Destroy, {});
      return Promise.resolve();
    };

    // handshake: retried until the player page answers (it may still be loading)
    self._connect = function () {
      return new Promise(function (resolve, reject) {
        var tries = 0;
        var tick = function () {
          if (ready || destroyed) return;
          if (++tries > 100) { reject(new Error("the player did not answer (is the page allowed to embed this video?)")); return; }
          var call = ++calls;
          pending[call] = { resolve: function () { ready = true; resolve(self); }, reject: function () {}, timer: null };
          try { iframe.contentWindow.postMessage({ ms: "msapi", v: 1, id: id, call: call, method: "hello", args: [] }, origin); } catch (e) { /* not loaded */ }
          setTimeout(function () { if (!ready) { delete pending[call]; tick(); } }, 150);
        };
        tick();
      });
    };
  }

  function makeIframe(el, src, o) {
    var iframe = el;
    if (el.tagName !== "IFRAME") {
      iframe = document.createElement("iframe");
      iframe.id = el.id;
      el.parentNode.replaceChild(iframe, el);
    }
    var size = o.size || {};
    var dim = function (v) { return typeof v === "number" ? v + "px" : String(v); };
    if (size.width !== undefined) iframe.style.width = dim(size.width);
    if (size.height !== undefined) iframe.style.height = dim(size.height);
    if (!iframe.style.width && !iframe.getAttribute("width")) iframe.style.width = "100%";
    if (!iframe.style.height && !iframe.getAttribute("height")) iframe.style.aspectRatio = "16 / 9";
    iframe.style.border = "none";
    iframe.setAttribute("allow", "autoplay; fullscreen; picture-in-picture; encrypted-media; clipboard-write; screen-wake-lock");
    iframe.setAttribute("allowfullscreen", "");
    if (iframe.getAttribute("src") !== src) iframe.setAttribute("src", src);
    return iframe;
  }

  var factory = {
    Events: FactoryEvents,
    create: function (elementId, options) {
      var o = options || {};
      if (instances[elementId]) return Promise.resolve(instances[elementId]);
      var el = document.getElementById(elementId);
      if (!el) return Promise.reject(new Error("no element with id " + elementId));
      if (!o.url) return Promise.reject(new Error("options.url is required"));
      var target;
      try { target = embedURL(o.url, o); } catch (e) { return Promise.reject(e); }
      var iframe = makeIframe(el, target.src, o);
      var p = new Player(iframe, target.origin, elementId);
      instances[elementId] = p;
      return p._connect().then(function (player) { factoryEmit(FactoryEvents.Created, player); return player; },
        function (err) { delete instances[elementId]; throw err; });
    }
  };
  factoryEmit = Emitter(factory);
  API.factory = factory;

  // ---- auto-connect: iframes with ?enableIframeApi -----------------------------------
  function connectExisting() {
    var frames = document.querySelectorAll("iframe[src*='enableIframeApi']");
    Array.prototype.forEach.call(frames, function (f) {
      var u;
      try { u = new URL(f.src, location.href); } catch (e) { return; }
      if (!f.id) f.id = "msp-auto-" + (++seq);
      if (instances[f.id]) return;
      var p = new Player(f, u.origin, f.id);
      instances[f.id] = p;
      p._connect().then(function (player) {
        factoryEmit(FactoryEvents.Created, player);
        if (typeof window.onKinescopeIframeAPIReady === "function") window.onKinescopeIframeAPIReady(factory);
      }, function () { delete instances[f.id]; });
    });
  }

  function announce() {
    if (autoConnect) { connectExisting(); return; }
    if (typeof window.onKinescopeIframeAPIReady === "function") window.onKinescopeIframeAPIReady(factory);
  }
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", announce);
  else setTimeout(announce, 0);
})();
