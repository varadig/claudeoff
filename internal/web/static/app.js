// claudeoff dashboard: szűrők automatikus alkalmazása és parancs másolása. Külső függőség nincs.
(function () {
  var form = document.getElementById("filters");
  if (form) {
    var submit = function () {
      // Üres mezők ne kerüljenek az URL-be.
      Array.prototype.forEach.call(form.elements, function (el) { el.disabled = el.name && el.value === ""; });
      form.submit();
    };
    var timer;
    var q = form.querySelector('input[name="q"]');
    if (q) {
      q.addEventListener("input", function () { clearTimeout(timer); timer = setTimeout(submit, 350); });
      // A fókusz és a kurzor maradjon a keresőmezőben újratöltés után.
      if (q.value) { q.focus(); q.setSelectionRange(q.value.length, q.value.length); }
    }
    Array.prototype.forEach.call(form.querySelectorAll("select"), function (s) { s.addEventListener("change", submit); });
  }
  // Clipboard API csak biztonságos (https) környezetben van; http-n a régi execCommand kell.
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
