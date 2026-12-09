// claudeoff dashboard: auto-apply filters and copy commands. No external dependencies.
(function () {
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
  // The Clipboard API exists only in a secure (https) context; over http the old execCommand is needed.
  Array.prototype.forEach.call(document.querySelectorAll("[data-copy]"), function (btn) {
    btn.addEventListener("click", function () {
      var input = document.getElementById(btn.getAttribute("data-copy"));
      input.select();
      var done = function () { btn.textContent = "Másolva ✓"; setTimeout(function () { btn.textContent = "Másolás"; }, 1500); };
      if (navigator.clipboard && window.isSecureContext) { navigator.clipboard.writeText(input.value).then(done); }
      else if (document.execCommand("copy")) { done(); }
    });
  });
})();
