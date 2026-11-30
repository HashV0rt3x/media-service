/* media-service embed helper for the PARENT page (optional, recommended).
   <script src="https://MEDIA_HOST/embed/assets/embed-sdk.js" defer></script>
   It lets the player expand its iframe to the whole viewport on devices without the
   Fullscreen API for elements (iPhone), so the viewer watermark stays visible.
   Only messages coming from the iframe's own window and from the media origin are honoured. */
(function () {
  "use strict";
  var script = document.currentScript;
  var mediaOrigin = script ? new URL(script.src).origin : null;
  var saved = new WeakMap();
  function frameFor(source) {
    var frames = document.getElementsByTagName("iframe");
    for (var i = 0; i < frames.length; i++) {
      if (frames[i].contentWindow === source) return frames[i];
    }
    return null;
  }
  window.addEventListener("message", function (e) {
    if (!e.data || e.data.type !== "media-service:fullscreen") return;
    if (mediaOrigin && e.origin !== mediaOrigin) return;
    var f = frameFor(e.source);
    if (!f) return;
    if (e.data.active) {
      if (!saved.has(f)) saved.set(f, f.getAttribute("style") || "");
      f.setAttribute("style", "position:fixed;inset:0;width:100vw;height:100vh;height:100dvh;border:0;z-index:2147483647;background:#000");
      document.documentElement.style.overflow = "hidden";
    } else if (saved.has(f)) {
      f.setAttribute("style", saved.get(f));
      saved.delete(f);
      document.documentElement.style.overflow = "";
    }
  });
})();
