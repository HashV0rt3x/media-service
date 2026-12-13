/* media-service embed player: hls.js (or native HLS on Safari/iOS) + moving viewer watermark.
   Configuration comes from data-* attributes (no inline script; strict CSP). */
(function () {
  "use strict";
  var root = document.getElementById("player");
  if (!root) return; // the admin panel loads this script for a #player that may be gone by now (a closed quick look)
  var video = root.querySelector("video");
  var msg = document.getElementById("msg");
  var fsBtn = document.getElementById("fs");
  var cfg = root.dataset;

  function showMessage(text) {
    msg.textContent = text;
    msg.hidden = false;
  }
  var prefs = (navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language || ""])
    .map(function (l) { return String(l).toLowerCase().split("-")[0]; });
  // Messages in the viewer's language (uz, ru, en).
  var MSG = {
    uz: { expired: "Video havolasining muddati tugadi. Sahifani yangilang.", refused: "Bu brauzerda videoni ijro etib bo\u02bblmadi. Sahifani yangilang yoki boshqa brauzerda oching.", broken: "Bu videoni ijro etib bo\u02bblmaydi.", unsupported: "Brauzeringiz bu videoni ijro eta olmaydi." },
    ru: { expired: "\u0421\u0440\u043e\u043a \u0434\u0435\u0439\u0441\u0442\u0432\u0438\u044f \u0441\u0441\u044b\u043b\u043a\u0438 \u043d\u0430 \u0432\u0438\u0434\u0435\u043e \u0438\u0441\u0442\u0451\u043a. \u041e\u0431\u043d\u043e\u0432\u0438\u0442\u0435 \u0441\u0442\u0440\u0430\u043d\u0438\u0446\u0443.", refused: "\u041d\u0435 \u0443\u0434\u0430\u043b\u043e\u0441\u044c \u0432\u043e\u0441\u043f\u0440\u043e\u0438\u0437\u0432\u0435\u0441\u0442\u0438 \u0432\u0438\u0434\u0435\u043e \u0432 \u044d\u0442\u043e\u043c \u0431\u0440\u0430\u0443\u0437\u0435\u0440\u0435. \u041e\u0431\u043d\u043e\u0432\u0438\u0442\u0435 \u0441\u0442\u0440\u0430\u043d\u0438\u0446\u0443 \u0438\u043b\u0438 \u043e\u0442\u043a\u0440\u043e\u0439\u0442\u0435 \u0435\u0451 \u0432 \u0434\u0440\u0443\u0433\u043e\u043c \u0431\u0440\u0430\u0443\u0437\u0435\u0440\u0435.", broken: "\u042d\u0442\u043e \u0432\u0438\u0434\u0435\u043e \u043d\u0435 \u043c\u043e\u0436\u0435\u0442 \u0431\u044b\u0442\u044c \u0432\u043e\u0441\u043f\u0440\u043e\u0438\u0437\u0432\u0435\u0434\u0435\u043d\u043e.", unsupported: "\u0412\u0430\u0448 \u0431\u0440\u0430\u0443\u0437\u0435\u0440 \u043d\u0435 \u043c\u043e\u0436\u0435\u0442 \u0432\u043e\u0441\u043f\u0440\u043e\u0438\u0437\u0432\u0435\u0441\u0442\u0438 \u044d\u0442\u043e \u0432\u0438\u0434\u0435\u043e." },
    en: { expired: "This playback link has expired. Please reload the page.", refused: "This video could not be played in this browser. Reload the page or open it in another browser.", broken: "This video cannot be played.", unsupported: "Your browser cannot play this video." }
  };
  var M = MSG[prefs.filter(function (l) { return MSG[l]; })[0] || "en"];

  // gone: the player was removed from the page (the admin panel swaps it out without a page load)
  var gone = function () { return !root.isConnected; };

  if (cfg.poster) video.poster = cfg.poster;
  video.addEventListener("contextmenu", function (e) { e.preventDefault(); });

  // ---- link refresh (Phase 18, ADR 0018) ------------------------------------------------
  // A page that runs this player gets a short-lived HLS link (data-expires-in seconds) and the
  // endpoint that renews it (data-refresh), authenticated by the page's embed token (data-token),
  // its page token (data-page, token-less compatibility pages) or the admin session (CSRF meta).
  // hls.js: every request uses the current link (xhrSetup); a link close to expiry is renewed
  // first, and one 403 is retried with a fresh link. Native HLS (iOS before 17.1, some in-app
  // browsers): the source is swapped for a fresh link at the current position before expiry.
  // A failure that remains is shown and reported once (data-event; no tokens in the report).
  var HLS_PREFIX = /\/hls\/[A-Za-z0-9_-]+\/\d+(?:\/[la])?\/[0-9a-f-]{36}(?=\/)/;
  var csrf = (document.querySelector('meta[name="csrf-token"]') || {}).content || "";
  var link = {
    prefix: (String(cfg.src || "").match(HLS_PREFIX) || [""])[0],
    lifetime: Math.max(0, parseInt(cfg.expiresIn, 10) || 0) * 1000,
    expiresAt: 0,
    page: cfg.page || "",
    stale: false,      // a request was refused: renew before the next one
    dead: false,       // the page's credential is no longer accepted
    stopped: false,    // a failure is on screen: no more renewals
    backoffUntil: 0,
    notBefore: 0,      // at most one renewal every 5 s
    refreshes: 0
  };
  link.expiresAt = Date.now() + link.lifetime;
  var canRefresh = !!(cfg.refresh && link.prefix && link.lifetime > 0 && window.fetch && window.Promise);
  var lead = function () { return Math.min(120000, link.lifetime / 4); };
  var due = function () {
    var now = Date.now();
    return !link.dead && !link.stopped && now >= link.backoffUntil && (link.stale || (now >= link.notBefore && now >= link.expiresAt - lead()));
  };
  var rewrite = function (url) { return link.prefix ? String(url).replace(HLS_PREFIX, link.prefix) : url; };
  var reported = false;
  function report(event, engine, detail) {
    if (reported || !cfg.event || !window.fetch) return;
    reported = true;
    var body = { event: event, engine: engine, detail: String(detail || "").replace(/[^A-Za-z0-9 _.:\/-]/g, "").slice(0, 64) };
    if (cfg.token) body.token = cfg.token; else if (link.page) body.page = link.page;
    try {
      fetch(cfg.event, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
        credentials: "same-origin", keepalive: true }).catch(function () { /* best effort */ });
    } catch (e) { /* best effort */ }
  }
  var pending = null;
  function refreshLink() {
    if (pending) return pending;
    var body = {};
    if (cfg.token) body.token = cfg.token; else if (link.page) body.page = link.page;
    var headers = { "Content-Type": "application/json", "Accept": "application/json" };
    if (csrf) headers["X-CSRF-Token"] = csrf;
    pending = fetch(cfg.refresh, { method: "POST", headers: headers, body: JSON.stringify(body), credentials: "same-origin", cache: "no-store" })
      .then(function (r) {
        if (!r.ok) { var e = new Error("refresh " + r.status); e.status = r.status; throw e; }
        return r.json();
      })
      .then(function (j) {
        if (!j || typeof j.prefix !== "string" || !HLS_PREFIX.test(j.prefix + "/")) throw new Error("refresh answer");
        link.prefix = j.prefix;
        link.lifetime = Math.max(0, j.expires_in | 0) * 1000;
        link.expiresAt = Date.now() + link.lifetime;
        link.notBefore = Date.now() + 5000;
        if (j.page) link.page = j.page;
        link.stale = false;
        link.refreshes++;
        pending = null;
        return true;
      }, function (e) {
        pending = null;
        var st = e && e.status;
        if (st >= 400 && st < 500 && st !== 429) { // the credential expired or the video went away
          link.dead = true;
          report("refresh_failed", hls ? "hls.js" : "native", "status " + st);
        } else {
          link.backoffUntil = Date.now() + 10000;
        }
        return false;
      });
    return pending;
  }
  function ensureFresh() { return canRefresh && due() ? refreshLink() : Promise.resolve(true); }
  // One retry of a refused request, with a fresh link (hls.js retries no 4xx by itself).
  function retryRefused(rc, count, isTimeout, response, retry) {
    if (response && response.code === 403 && !link.dead) {
      if (count < 1) { link.stale = true; return true; }
      return false;
    }
    return retry;
  }
  function withRetry(policy) { // hls.js load policy with retryRefused (copied by hand: it holds Infinity)
    var d = (policy && policy.default) || {}, copy = {}, er = {}, k;
    for (k in d) copy[k] = d[k];
    var src = d.errorRetry || { maxNumRetry: 1, retryDelayMs: 1000, maxRetryDelayMs: 8000 };
    for (k in src) er[k] = src[k];
    er.shouldRetry = retryRefused;
    copy.errorRetry = er;
    return { "default": copy };
  }
  function refused(engine, detail) {
    link.stopped = true;
    if (link.dead) { showMessage(M.expired); return; }
    showMessage(M.refused);
    report("playback_refused", engine, detail);
  }

  // ---- playback -----------------------------------------------------------------------
  var hls = null;
  function attach() {
    if (window.Hls && window.Hls.isSupported()) {
      var hcfg = { capLevelToPlayerSize: true, maxBufferLength: 30, backBufferLength: 60 };
      if (canRefresh) {
        var D = window.Hls.DefaultConfig || {};
        hcfg.xhrSetup = function (xhr, url) {
          return ensureFresh().then(function () { xhr.open("GET", rewrite(url), true); });
        };
        hcfg.manifestLoadPolicy = withRetry(D.manifestLoadPolicy);
        hcfg.playlistLoadPolicy = withRetry(D.playlistLoadPolicy);
        hcfg.fragLoadPolicy = withRetry(D.fragLoadPolicy);
      }
      hls = new window.Hls(hcfg);
      hls.on(window.Hls.Events.ERROR, function (_evt, data) {
        if (!data.fatal) return;
        var code = data.response && data.response.code;
        if (code === 403 || code === 410) {
          if (canRefresh) refused("hls.js", (data.details || "") + " " + code);
          else showMessage(M.expired);
          hls.destroy();
          return;
        }
        if (data.type === window.Hls.ErrorTypes.NETWORK_ERROR) {
          hls.startLoad();
        } else if (data.type === window.Hls.ErrorTypes.MEDIA_ERROR) {
          hls.recoverMediaError();
        } else {
          showMessage(M.broken);
          hls.destroy();
        }
      });
      hls.loadSource(cfg.src);
      hls.attachMedia(video);
      return;
    }
    if (video.canPlayType("application/vnd.apple.mpegurl")) {
      video.src = cfg.src; // Safari / iOS native HLS
      if (canRefresh) {
        nativeRefresh();
        return;
      }
      video.addEventListener("error", function () { showMessage(M.expired); });
      return;
    }
    showMessage(M.unsupported);
  }

  // Native HLS cannot rewrite its requests: before the link expires (while playing; a paused
  // player renews when it resumes) the source is swapped for a fresh one at the same position.
  // A media error gets one renewal; a second one is shown and reported.
  function nativeRefresh() {
    var retried = false, renewing = null, timer = 0;
    var swap = function (resume) {
      var t = video.currentTime, rate = video.playbackRate;
      video.src = rewrite(cfg.src);
      var ready = function () {
        video.removeEventListener("loadedmetadata", ready);
        if (t > 0) { try { video.currentTime = t; } catch (e) { /* not seekable yet */ } }
        video.playbackRate = rate;
        if (resume) { var p = video.play(); if (p && p.catch) p.catch(function () { /* needs a tap */ }); }
      };
      video.addEventListener("loadedmetadata", ready);
    };
    var renew = function (resume) {
      if (!renewing) {
        renewing = refreshLink().then(function (ok) {
          renewing = null;
          if (ok && !link.stopped) { swap(resume); schedule(); }
          return ok;
        });
      }
      return renewing;
    };
    var schedule = function () {
      clearTimeout(timer);
      if (link.dead || link.stopped || gone()) return;
      timer = setTimeout(function () {
        if (!gone() && !video.paused && !link.stopped) renew(true);
      }, Math.max(5000, link.expiresAt - lead() - Date.now()));
    };
    video.addEventListener("play", function () {
      if (renewing || link.stopped) return;
      if (due()) renew(true); else schedule();
    });
    video.addEventListener("playing", function () { retried = false; });
    video.addEventListener("error", function () {
      if (renewing || link.stopped) return; // a fresh source is on its way, or the failure is shown
      var detail = "media error " + (video.error ? video.error.code : 0);
      if (!retried && !link.dead) {
        retried = true;
        link.stale = true;
        renew(!video.paused).then(function (ok) { if (!ok) refused("native", detail); });
        return;
      }
      refused("native", detail);
    });
  }
  attach();
  window.MSPlayer = { video: video, hls: function () { return hls; },
    link: function () { return { prefix: link.prefix, expiresAt: link.expiresAt, refreshes: link.refreshes, dead: link.dead }; } };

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
  var tick = setInterval(function () {
    if (gone()) { clearInterval(tick); return; }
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
  var qoeTimer = setInterval(function () {
    sendQoE(false);
    if (gone()) clearInterval(qoeTimer);
  }, 30000);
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
    var guard = null;
    var ensure = function () {
      // A player taken off the page stops guarding: re-attaching inside a detached root would
      // trigger the observer again forever and freeze the page.
      if (gone()) { if (guard) guard.disconnect(); return; }
      if (wm.parentNode !== root) root.appendChild(wm);
      if (wm.textContent !== cfg.viewer) wm.textContent = cfg.viewer;
      wm.removeAttribute("hidden");
      wm.style.display = "";
      wm.style.visibility = "";
      wm.style.opacity = "";
    };
    root.appendChild(wm);
    place();
    // Re-attach if someone removes or hides it via devtools (a deterrent, not DRM).
    guard = new MutationObserver(ensure);
    guard.observe(root, { childList: true, subtree: true, attributes: true, characterData: true });
    var move = function () {
      if (gone()) return;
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
  var announceFS = function (type) {
    try { root.dispatchEvent(new CustomEvent("ms-fullscreen", { detail: { active: !!fsElement() || isPseudo(), type: type } })); } catch (e) { /* old browsers */ }
  };
  var setPseudo = function (on) {
    root.classList.toggle("pseudo-fs", on);
    document.documentElement.classList.toggle("pseudo-fs-active", on);
    fsBtn.setAttribute("aria-pressed", on ? "true" : "false");
    notifyParent(on);
    announceFS("pseudo");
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
  document.addEventListener("fullscreenchange", function () { announceFS("video"); });
  document.addEventListener("webkitfullscreenchange", function () { announceFS("video"); });
  window.MSPlayer.fullscreen = {
    active: function () { return !!fsElement() || isPseudo(); },
    set: function (on) { if ((!!fsElement() || isPseudo()) !== !!on) toggle(); }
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

  // ---- audio languages and subtitles ---------------------------------------------------------
  // Menus for the HLS alternate audio ("aud") and subtitle ("subs") groups. Cues are drawn by
  // us above the watermark (also in the iPhone pseudo fullscreen); the browser's own cue
  // rendering is kept hidden. The viewer's choice is remembered in localStorage.
  var ENDONYM = { uz: "O\u02bbzbekcha", ru: "\u0420\u0443\u0441\u0441\u043a\u0438\u0439", en: "English",
    kk: "\u049a\u0430\u0437\u0430\u049b\u0448\u0430", tg: "\u0422\u043e\u04b7\u0438\u043a\u04e3",
    ky: "\u041a\u044b\u0440\u0433\u044b\u0437\u0447\u0430", tr: "T\u00fcrk\u00e7e" };
  var UI = {
    uz: { audio: "Audio tili", subs: "Subtitrlar", off: "O\u02bbchiq" },
    ru: { audio: "\u042f\u0437\u044b\u043a \u0430\u0443\u0434\u0438\u043e", subs: "\u0421\u0443\u0431\u0442\u0438\u0442\u0440\u044b", off: "\u0412\u044b\u043a\u043b." },
    en: { audio: "Audio language", subs: "Subtitles", off: "Off" }
  };
  var T = UI[prefs.filter(function (l) { return UI[l]; })[0] || "en"];
  var store = {
    get: function (k) { try { return window.localStorage.getItem("ms-player:" + k); } catch (e) { return null; } },
    set: function (k, v) { try { window.localStorage.setItem("ms-player:" + k, v); } catch (e) { /* private mode */ } }
  };
  var lang2 = function (l) { return String(l || "").toLowerCase().split("-")[0]; };
  var nameOf = function (t) { return t.name || t.label || ENDONYM[lang2(t.lang || t.language)] || lang2(t.lang || t.language) || "?"; };

  var bar = document.createElement("div");
  bar.className = "ctl-bar";
  root.appendChild(bar);
  bar.appendChild(fsBtn);
  var cueBox = document.createElement("div");
  cueBox.className = "cues";
  cueBox.setAttribute("aria-live", "off");
  cueBox.hidden = true;
  root.appendChild(cueBox);

  // A menu button with a role="menu" list of radio items; arrows, Home/End, Escape, Tab.
  function makeMenu(id, label, text) {
    var wrap = document.createElement("div");
    wrap.className = "ctl-wrap";
    wrap.hidden = true;
    var btn = document.createElement("button");
    btn.type = "button";
    btn.className = "ctl-btn";
    btn.id = id + "-btn";
    btn.textContent = text;
    btn.setAttribute("aria-haspopup", "menu");
    btn.setAttribute("aria-expanded", "false");
    btn.setAttribute("aria-controls", id + "-menu");
    btn.setAttribute("aria-label", label);
    var menu = document.createElement("div");
    menu.className = "ctl-menu";
    menu.id = id + "-menu";
    menu.setAttribute("role", "menu");
    menu.setAttribute("aria-label", label);
    menu.hidden = true;
    wrap.appendChild(btn);
    wrap.appendChild(menu);
    bar.insertBefore(wrap, fsBtn);
    var m = { wrap: wrap, btn: btn, menu: menu, label: label, onpick: null };
    var items = function () { return Array.prototype.slice.call(menu.querySelectorAll("[role=menuitemradio]")); };
    m.open = function (focusLast) {
      closeAll();
      menu.hidden = false;
      bar.classList.add("open");
      btn.setAttribute("aria-expanded", "true");
      var list = items(), cur = menu.querySelector("[aria-checked=true]") || list[0];
      (focusLast ? list[list.length - 1] : cur).focus();
    };
    m.close = function (refocus) {
      if (menu.hidden) return;
      menu.hidden = true;
      bar.classList.remove("open");
      btn.setAttribute("aria-expanded", "false");
      if (refocus) btn.focus();
    };
    btn.addEventListener("click", function () { if (menu.hidden) m.open(false); else m.close(false); });
    btn.addEventListener("keydown", function (e) {
      if (e.key === "ArrowDown" || e.key === "ArrowUp") { e.preventDefault(); m.open(e.key === "ArrowUp"); }
    });
    menu.addEventListener("keydown", function (e) {
      var list = items(), i = list.indexOf(document.activeElement);
      var go = function (n) { e.preventDefault(); list[(n + list.length) % list.length].focus(); };
      switch (e.key) {
        case "ArrowDown": go(i + 1); break;
        case "ArrowUp": go(i - 1); break;
        case "Home": go(0); break;
        case "End": go(list.length - 1); break;
        case "Escape": e.preventDefault(); m.close(true); break;
        case "Tab": m.close(false); break;
        case "Enter": case " ": e.preventDefault(); if (document.activeElement.click) document.activeElement.click(); break;
      }
    });
    m.set = function (entries, current) { // entries: [{key, label, lang}]
      menu.textContent = "";
      entries.forEach(function (en) {
        var it = document.createElement("button");
        it.type = "button";
        it.setAttribute("role", "menuitemradio");
        it.setAttribute("aria-checked", en.key === current ? "true" : "false");
        it.tabIndex = -1;
        it.dataset.key = en.key;
        if (en.lang) it.lang = en.lang;
        it.textContent = en.label;
        it.addEventListener("click", function () { m.close(true); if (m.onpick) m.onpick(en.key); });
        menu.appendChild(it);
      });
    };
    m.check = function (key) {
      items().forEach(function (it) { it.setAttribute("aria-checked", it.dataset.key === key ? "true" : "false"); });
    };
    return m;
  }
  var menus = [];
  function closeAll() { menus.forEach(function (m) { m.close(false); }); }
  var audioMenu = makeMenu("audio", T.audio, "\u266b");
  var subsMenu = makeMenu("subs", T.subs, "CC");
  menus.push(audioMenu, subsMenu);
  document.addEventListener("click", function (e) { if (!bar.contains(e.target)) closeAll(); });

  // Track access for hls.js and for native HLS (Safari/iOS).
  var A = {
    list: function () {
      if (hls) return hls.audioTracks.map(function (t, i) { return { key: String(i), label: nameOf(t), lang: lang2(t.lang), def: !!t.default }; });
      var at = video.audioTracks, out = [];
      for (var i = 0; at && i < at.length; i++) out.push({ key: String(i), label: nameOf(at[i]), lang: lang2(at[i].language), def: at[i].enabled });
      return out;
    },
    current: function () {
      if (hls) return String(hls.audioTrack);
      var at = video.audioTracks;
      for (var i = 0; at && i < at.length; i++) if (at[i].enabled) return String(i);
      return "0";
    },
    select: function (key) {
      var i = parseInt(key, 10);
      if (hls) { hls.audioTrack = i; return; }
      var at = video.audioTracks;
      for (var j = 0; at && j < at.length; j++) at[j].enabled = j === i;
    }
  };
  var nativeText = function () {
    var out = [], tt = video.textTracks;
    for (var i = 0; tt && i < tt.length; i++) if (tt[i].kind === "subtitles" || tt[i].kind === "captions" || tt[i].kind === "forced") out.push(tt[i]);
    return out;
  };
  var S = {
    list: function () {
      if (hls) return hls.subtitleTracks.map(function (t, i) { return { key: String(i), label: nameOf(t), lang: lang2(t.lang), def: !!t.default, forced: !!t.forced }; });
      return nativeText().map(function (t, i) { return { key: String(i), label: nameOf(t), lang: lang2(t.language), def: false, forced: t.kind === "forced" }; });
    },
    select: function (key) { // "off" or index
      var i = key === "off" ? -1 : parseInt(key, 10);
      if (hls) { hls.subtitleDisplay = false; hls.subtitleTrack = i; }
      nativeText().forEach(function (t, j) { if (!hls) t.mode = j === i ? "hidden" : "disabled"; });
      hookCues();
    }
  };
  var chosenSubs = "off";

  // Cues: render the active cues of the selected (hidden) text track.
  function renderCues() {
    cueBox.textContent = "";
    var shown = 0;
    nativeText().forEach(function (t) {
      if (t.mode === "showing") t.mode = "hidden"; // we draw the cues ourselves
      if (t.mode !== "hidden" || !t.activeCues) return;
      for (var i = 0; i < t.activeCues.length; i++) {
        var c = t.activeCues[i], line = document.createElement("div");
        line.className = "cue";
        if (typeof c.getCueAsHTML === "function") line.appendChild(c.getCueAsHTML());
        else line.textContent = String(c.text || "").replace(/<[^>]*>/g, "");
        cueBox.appendChild(line);
        shown++;
      }
    });
    cueBox.hidden = shown === 0;
    root.dataset.cue = cueBox.textContent;
  }
  function hookCues() {
    nativeText().forEach(function (t) {
      if (!t.msHooked) { t.msHooked = true; t.addEventListener("cuechange", renderCues); }
    });
    renderCues();
  }
  if (video.textTracks && video.textTracks.addEventListener) {
    video.textTracks.addEventListener("addtrack", hookCues);
    video.textTracks.addEventListener("change", function () { setTimeout(renderCues, 0); });
  }

  // Preferred choice: stored by the viewer, else the browser's languages, else the video's default.
  function pick(list, stored, useBrowser) {
    var byLang = function (l) { return list.filter(function (t) { return t.lang === l && !t.forced; })[0]; };
    if (stored && byLang(stored)) return byLang(stored).key;
    if (useBrowser) {
      for (var i = 0; i < prefs.length; i++) if (byLang(prefs[i])) return byLang(prefs[i]).key;
    }
    var d = list.filter(function (t) { return t.def && !t.forced; })[0];
    return d ? d.key : null;
  }
  function audioLang() {
    var cur = A.current(), t = A.list().filter(function (x) { return x.key === cur; })[0];
    return t ? t.lang : "";
  }
  function applySubs(key) { // forced subtitles follow the audio language when subtitles are off
    var list = S.list();
    var real = key;
    if (key === "off") {
      var f = list.filter(function (t) { return t.forced && t.lang === audioLang(); })[0];
      if (f) real = f.key;
    }
    S.select(real);
    subsMenu.check(key);
    var t = list.filter(function (x) { return x.key === key; })[0];
    root.dataset.subsLang = t ? t.lang : "off";
    subsMenu.btn.classList.toggle("on", key !== "off");
    subsMenu.btn.setAttribute("aria-label", T.subs + ": " + (t ? t.label : T.off));
  }
  function refreshAudioLabel() {
    var cur = A.current(), t = A.list().filter(function (x) { return x.key === cur; })[0];
    audioMenu.check(cur);
    root.dataset.audioLang = t ? t.lang : "";
    audioMenu.btn.textContent = t && t.lang && t.lang !== "und" ? t.lang.toUpperCase() : "\u266b";
    audioMenu.btn.setAttribute("aria-label", T.audio + ": " + (t ? t.label : ""));
  }
  var initialised = { audio: false, subs: false };
  function setupAudio() {
    var list = A.list();
    audioMenu.wrap.hidden = list.length < 2;
    audioMenu.set(list, A.current());
    if (!initialised.audio && list.length) {
      initialised.audio = true;
      var k = pick(list, store.get("audio"), true);
      if (k !== null && k !== A.current()) A.select(k);
    }
    refreshAudioLabel();
  }
  function setupSubs() {
    var list = S.list().filter(function (t) { return !t.forced; });
    subsMenu.wrap.hidden = list.length === 0;
    var entries = [{ key: "off", label: T.off }].concat(list);
    if (!initialised.subs && S.list().length) {
      initialised.subs = true;
      var stored = store.get("subs");
      chosenSubs = stored === "off" ? "off" : (pick(list, stored, false) || "off");
    }
    subsMenu.set(entries, chosenSubs);
    applySubs(chosenSubs);
  }
  audioMenu.onpick = function (key) {
    A.select(key);
    var t = A.list().filter(function (x) { return x.key === key; })[0];
    if (t) store.set("audio", t.lang);
    refreshAudioLabel();
    applySubs(chosenSubs); // forced subtitles follow the audio
  };
  subsMenu.onpick = function (key) {
    chosenSubs = key;
    var t = S.list().filter(function (x) { return x.key === key; })[0];
    store.set("subs", t ? t.lang : "off");
    applySubs(key);
  };
  if (hls) {
    hls.subtitleDisplay = false;
    hls.on(window.Hls.Events.AUDIO_TRACKS_UPDATED, setupAudio);
    hls.on(window.Hls.Events.AUDIO_TRACK_SWITCHED, refreshAudioLabel);
    hls.on(window.Hls.Events.SUBTITLE_TRACKS_UPDATED, setupSubs);
    hls.on(window.Hls.Events.MANIFEST_PARSED, function () { setupAudio(); setupSubs(); });
  } else {
    video.addEventListener("loadedmetadata", function () { setupAudio(); setupSubs(); });
    if (video.audioTracks && video.audioTracks.addEventListener) video.audioTracks.addEventListener("change", refreshAudioLabel);
  }
  window.MSPlayer.tracks = {
    audio: function () { return { list: A.list(), current: A.current() }; },
    subtitles: function () { return { list: S.list(), current: chosenSubs }; },
    setAudio: function (lang) { var t = A.list().filter(function (x) { return x.lang === lang; })[0]; if (t) audioMenu.onpick(t.key); },
    setSubtitles: function (lang) {
      var t = S.list().filter(function (x) { return x.lang === lang && !x.forced; })[0];
      subsMenu.onpick(t ? t.key : "off");
    }
  };
})();
