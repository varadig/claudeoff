// claudeoff dashboard: auto-apply filters and copy commands. No external dependencies.
(function () {
  // The login cookie flag is set by the server only after a login; without it there is nothing to log out of.
  var lo = document.getElementById("logout");
  if (lo && document.cookie.indexOf("claudeoff_loggedin=1") !== -1) { lo.hidden = false; }
  var form = document.getElementById("filters");
  if (form) {
    var submit = function () {
      // Empty fields should not end up in the URL.
      Array.prototype.forEach.call(form.elements, function (el) { el.disabled = el.name && el.value === ""; });
      form.submit();
    };
    var timer;
    var q = form.querySelector('input[name="q"]');
    if (q) {
      q.addEventListener("input", function () { clearTimeout(timer); timer = setTimeout(submit, 350); });
      // Keep the focus and cursor in the search field after reloading.
      if (q.value) { q.focus(); q.setSelectionRange(q.value.length, q.value.length); }
    }
    Array.prototype.forEach.call(form.querySelectorAll("select"), function (s) { s.addEventListener("change", submit); });
  }
  // Buttons with data-confirm ask before submitting (a native confirm; the page has no scripts of its own).
  Array.prototype.forEach.call(document.querySelectorAll("[data-confirm]"), function (btn) {
    btn.addEventListener("click", function (e) { if (!window.confirm(btn.getAttribute("data-confirm"))) { e.preventDefault(); } });
  });
  // The Clipboard API exists only in a secure (https) context; over http the old execCommand is needed.
  Array.prototype.forEach.call(document.querySelectorAll("[data-copy]"), function (btn) {
    btn.addEventListener("click", function () {
      var input = document.getElementById(btn.getAttribute("data-copy"));
      input.select();
      var done = function () { btn.textContent = "Copied ✓"; setTimeout(function () { btn.textContent = "Copy"; }, 1500); };
      if (navigator.clipboard && window.isSecureContext) { navigator.clipboard.writeText(input.value).then(done); }
      else if (document.execCommand("copy")) { done(); }
    });
  });
})();
