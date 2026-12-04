// hsadmin-desk: the few behaviours htmx does not cover. Loaded as a file
// because the Content-Security-Policy forbids inline scripts.
(function () {
  'use strict';

  // <button data-copy="id"> copies the value of the element with that id.
  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest('[data-copy]');
    if (!btn) return;
    var el = document.getElementById(btn.getAttribute('data-copy'));
    if (!el) return;
    var text = 'value' in el ? el.value : el.textContent;
    var label = btn.textContent;
    var done = function (msg) {
      btn.textContent = msg;
      setTimeout(function () { btn.textContent = label; }, 2000);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () { done('Copied'); }, function () {
        if (el.select) el.select();
        done('Selected: copy it');
      });
    } else if (el.select) {
      el.select();
      done('Selected: copy it');
    }
  });

  // Read-only fields with class select-all select their text on focus.
  document.addEventListener('focusin', function (ev) {
    if (ev.target.classList && ev.target.classList.contains('select-all') && ev.target.select) {
      ev.target.select();
    }
  });
})();
