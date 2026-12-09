/* Safe settings for every tus upload of the admin UI (ADR 0015: "409 in the middle of a large
 * upload"). Loaded after tus.min.js and before the page's upload script.
 *
 * - Chunked: every PATCH carries at most one chunk (UPLOAD_CHUNK_MB on the server, default
 *   32 MiB, read from <meta name="upload-chunk-bytes">). A broken connection costs at most one
 *   chunk, and every proxy only ever sees bounded request bodies.
 * - Retry from the server's offset: on a network error, 409, 423, 429 or 5xx tus-js-client
 *   resumes from the stored upload URL, which always starts with HEAD; the next PATCH uses the
 *   offset the server reported, never the one the client had in mind.
 * - Exponential backoff with jitter (0, 1, 2, 4, 8, 16, then 30 s). tus-js-client resets the
 *   attempt counter whenever the offset moved, so a long upload over a flaky link keeps going
 *   while it makes progress and gives up after ~5 minutes without any.
 * - One PATCH in flight per upload: run() holds a lock named after the upload (Web Locks API,
 *   shared by all tabs of this origin; a localStorage lease where it is missing) for as long as
 *   the tus.Upload lives. A second tab or a second start of the same upload waits instead of
 *   racing the first one.
 */
(function () {
  "use strict";
  if (!window.tus) return;
  var meta = document.querySelector('meta[name="upload-chunk-bytes"]');
  var CHUNK = (meta && parseInt(meta.getAttribute("content"), 10)) || 32 * 1024 * 1024;
  var TAB = Math.random().toString(36).slice(2) + Date.now().toString(36);

  function delays() {
    var out = [0], d = 1000;
    for (var i = 0; i < 14; i++) {
      out.push(Math.round(d * (0.8 + Math.random() * 0.4)));
      d = Math.min(d * 2, 30000);
    }
    return out;
  }

  function shouldRetry(err) {
    var res = err && err.originalResponse, req = err && err.originalRequest;
    var st = res ? res.getStatus() : 0;
    // 409 on POST: the video already has an upload; creating it again cannot succeed
    if (st === 409 && req && req.getMethod && req.getMethod() === "POST") return false;
    return st === 0 || st === 409 || st === 423 || st === 429 || st >= 500;
  }

  function options(o) {
    o.chunkSize = CHUNK;
    o.retryDelays = delays();
    o.onShouldRetry = shouldRetry;
    o.parallelUploads = 1;
    return o;
  }

  function once(fn) {
    var done = false;
    return function () { if (!done) { done = true; fn(); } };
  }

  function readLease(k) {
    try { return JSON.parse(localStorage.getItem(k) || "null"); } catch (e) { return null; }
  }

  function writeLease(k) {
    try { localStorage.setItem(k, JSON.stringify({ tab: TAB, t: Date.now() })); } catch (e) { /* private mode */ }
  }

  // lock calls run(release) once this tab holds the lock named key, or busy() if another holder
  // has it right now.
  function lock(key, run, busy) {
    var name = "media-upload:" + key;
    if (navigator.locks && navigator.locks.request) {
      navigator.locks.request(name, { ifAvailable: true }, function (l) {
        if (!l) { busy(); return undefined; }
        return new Promise(function (resolve) { run(once(resolve)); });
      }).catch(function () { busy(); });
      return;
    }
    var k = "media-upload-lock:" + key, cur = readLease(k);
    if (cur && cur.tab !== TAB && Date.now() - cur.t < 8000) { busy(); return; }
    writeLease(k);
    setTimeout(function () { // two tabs racing for a free lease: the last writer wins
      var c = readLease(k);
      if (!c || c.tab !== TAB) { busy(); return; }
      var renew = setInterval(function () { writeLease(k); }, 2000);
      run(once(function () {
        clearInterval(renew);
        var c2 = readLease(k);
        if (c2 && c2.tab === TAB) localStorage.removeItem(k);
      }));
    }, 50);
  }

  // run starts an upload under its lock. create(done) builds and starts the tus.Upload and must
  // call done() from onSuccess and onError; busy() is called when another tab (or another
  // start in this tab) is uploading the same key. The returned handle's abort() stops the
  // upload and releases the lock.
  function run(key, create, busy) {
    var h = { up: null, release: null, stopped: false };
    h.abort = function () {
      h.stopped = true;
      if (h.up) h.up.abort(false);
      if (h.release) h.release();
    };
    lock(key, function (release) {
      h.release = release;
      if (h.stopped) { release(); return; }
      h.up = create(release);
    }, busy);
    return h;
  }

  window.tusSafe = { chunk: CHUNK, options: options, run: run, shouldRetry: shouldRetry, delays: delays };
})();
