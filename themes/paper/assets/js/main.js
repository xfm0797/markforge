/* Paper 主题交互脚本：深色模式、代码复制、目录高亮、图片灯箱（轻量）。 */
(function () {
  'use strict';

  // ---------- 深色模式 ----------
  var STORAGE_KEY = 'mf-theme';
  var root = document.documentElement;

  function applyTheme(theme) {
    root.setAttribute('data-theme', theme);
    try { localStorage.setItem(STORAGE_KEY, theme); } catch (e) { /* 隐私模式忽略 */ }
  }

  var saved = null;
  try { saved = localStorage.getItem(STORAGE_KEY); } catch (e) { /* ignore */ }
  if (saved === 'dark' || saved === 'light') {
    applyTheme(saved);
  } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
    applyTheme('dark');
  }

  var toggle = document.getElementById('theme-toggle');
  if (toggle) {
    toggle.addEventListener('click', function () {
      applyTheme(root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark');
    });
  }

  // ---------- 代码块复制 ----------
  var blocks = document.querySelectorAll('.post-content pre.chroma');
  Array.prototype.forEach.call(blocks, function (pre) {
    var wrap = document.createElement('div');
    wrap.className = 'code-wrap';
    pre.parentNode.insertBefore(wrap, pre);
    wrap.appendChild(pre);

    var btn = document.createElement('button');
    btn.className = 'copy-button';
    btn.type = 'button';
    btn.textContent = '复制';
    wrap.appendChild(btn);

    btn.addEventListener('click', function () {
      var code = pre.querySelector('code');
      var text = code ? code.innerText : pre.innerText;
      var done = function () {
        btn.textContent = '已复制';
        setTimeout(function () { btn.textContent = '复制'; }, 1600);
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done, function () { fallback(text, done); });
      } else {
        fallback(text, done);
      }
    });
  });

  function fallback(text, done) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); done(); } catch (e) { /* ignore */ }
    document.body.removeChild(ta);
  }

  // ---------- 目录滚动高亮 ----------
  var tocLinks = document.querySelectorAll('.toc-list a[href^="#"]');
  if (tocLinks.length) {
    var map = {};
    Array.prototype.forEach.call(tocLinks, function (a) {
      map[decodeURIComponent(a.getAttribute('href').slice(1))] = a;
    });
    var headings = Array.prototype.filter.call(
      document.querySelectorAll('.post-content h1, .post-content h2, .post-content h3, .post-content h4'),
      function (h) { return map[h.id]; }
    );

    var onScroll = function () {
      var current = null;
      var offset = 110;
      for (var i = 0; i < headings.length; i++) {
        if (headings[i].getBoundingClientRect().top <= offset) current = headings[i];
      }
      Array.prototype.forEach.call(tocLinks, function (a) { a.classList.remove('active'); });
      if (current && map[current.id]) map[current.id].classList.add('active');
    };

    var ticking = false;
    window.addEventListener('scroll', function () {
      if (!ticking) {
        window.requestAnimationFrame(function () { onScroll(); ticking = false; });
        ticking = true;
      }
    }, { passive: true });
    onScroll();
  }

  // ---------- 外链在小窗口内新开标签 ----------
  Array.prototype.forEach.call(document.querySelectorAll('.post-content a[href^="http"]'), function (a) {
    if (a.hostname && a.hostname !== window.location.hostname && !a.target) {
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
    }
  });
})();
