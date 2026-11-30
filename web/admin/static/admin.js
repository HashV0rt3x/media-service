/* Admin UI helpers (no inline handlers: strict CSP). */
(function () {
  "use strict";
  document.addEventListener("click", function (e) {
    var btn = e.target.closest("[data-copy]");
    if (!btn) return;
    var el = document.querySelector(btn.getAttribute("data-copy"));
    if (!el) return;
    var text = el.textContent.replace(/\s+/g, el.id === "totp-key" ? "" : " ").trim();
    if (navigator.clipboard) {
      navigator.clipboard.writeText(text).then(function () { btn.classList.add("copied"); });
    }
  });
  // <select data-autosubmit> submits its (GET) form on change.
  document.addEventListener("change", function (e) {
    if (e.target.matches("select[data-autosubmit]")) e.target.form.requestSubmit();
  });
})();
