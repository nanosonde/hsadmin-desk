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

  // Suggestion buttons (.suggest button[data-value]) add their value as a
  // new line to the list field of the same .tab-field.
  document.addEventListener('click', function (ev) {
    var btn = ev.target.closest('.suggest button[data-value]');
    if (!btn) return;
    var field = btn.closest('.tab-field');
    var ta = field && field.querySelector('textarea, input.form-control');
    if (!ta) return;
    var value = btn.getAttribute('data-value');
    // A textarea holds one entry per line, an input entries separated by spaces.
    var multi = ta.tagName === 'TEXTAREA';
    var items = ta.value.split(multi ? '\n' : /\s+/).map(function (l) { return l.trim(); }).filter(Boolean);
    if (items.indexOf(value) < 0) items.push(value);
    ta.value = multi ? items.join('\n') + '\n' : items.join(' ');
    ta.focus();
    ta.setSelectionRange(ta.value.length, ta.value.length);
  });

  // <textarea data-editor="hujson"> becomes a CodeMirror editor. The
  // textarea stays the form field: every change is copied back into it, so
  // htmx sends the current text. data-error-line marks a syntax error.
  function initEditors(root) {
    if (typeof CodeMirror === 'undefined') return;
    var areas = root.querySelectorAll ? root.querySelectorAll('textarea[data-editor="hujson"]') : [];
    Array.prototype.forEach.call(areas, function (ta) {
      if (ta.hasAttribute('data-editor-ready')) return;
      ta.setAttribute('data-editor-ready', '');
      var cm = CodeMirror.fromTextArea(ta, {
        mode: { name: 'javascript', json: true },
        lineNumbers: true,
        matchBrackets: true,
        indentUnit: 2,
        tabSize: 2,
        indentWithTabs: false,
        // Tab indents; Esc then Tab leaves the editor (keyboard users).
        extraKeys: { Esc: function (c) { c.getInputField().blur(); } }
      });
      cm.on('change', function () { cm.save(); });
      if (ta.classList.contains('is-invalid')) cm.getWrapperElement().classList.add('is-invalid');
      var line = parseInt(ta.getAttribute('data-error-line'), 10);
      if (line > 0 && line <= cm.lineCount()) {
        cm.addLineClass(line - 1, 'background', 'cm-error-line');
        cm.setCursor({ line: line - 1, ch: 0 });
        cm.scrollIntoView({ line: line - 1, ch: 0 }, 120);
      }
    });
  }
  // Before a swap htmx clones the page for its history cache (even with
  // historyCacheSize 0). Cloning copies the style attributes CodeMirror set
  // through the CSSOM, which the CSP then reports as inline styles. The page
  // is about to be replaced anyway: turn the editors back into textareas.
  document.addEventListener('htmx:beforeHistorySave', function (ev) {
    var root = (ev.detail && ev.detail.historyElt) || document.body;
    Array.prototype.forEach.call(root.querySelectorAll('.CodeMirror'), function (w) {
      if (w.CodeMirror) w.CodeMirror.toTextArea();
    });
    Array.prototype.forEach.call(root.querySelectorAll('[style]'), function (el) {
      el.removeAttribute('style');
    });
  });

  if (window.htmx) {
    htmx.onLoad(initEditors);
  } else {
    document.addEventListener('DOMContentLoaded', function () { initEditors(document); });
  }

  // Read-only fields with class select-all select their text on focus.
  document.addEventListener('focusin', function (ev) {
    if (ev.target.classList && ev.target.classList.contains('select-all') && ev.target.select) {
      ev.target.select();
    }
  });
})();
