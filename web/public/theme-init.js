(function () {
  try {
    var stored = localStorage.getItem('heroui-theme') || 'system';
    var resolved =
      stored === 'system'
        ? window.matchMedia('(prefers-color-scheme: dark)').matches
          ? 'dark'
          : 'light'
        : stored;
    var root = document.documentElement;
    root.classList.remove('light', 'dark');
    root.classList.add(resolved);
    root.setAttribute('data-theme', resolved);
    var skin = localStorage.getItem('bryfo-skin') || 'default';
    if (
      skin === 'default' ||
      skin === 'glass' ||
      skin === 'mouve' ||
      skin === 'brutalism' ||
      skin === 'contrast'
    ) {
      root.setAttribute('data-skin', skin);
    } else {
      root.setAttribute('data-skin', 'default');
    }

    var langPref = localStorage.getItem('bryfo-lang') || 'auto';
    var resolvedLang = 'en';
    if (langPref === 'zh-CN' || langPref === 'en') {
      resolvedLang = langPref;
    } else if (typeof navigator !== 'undefined') {
      var navLangs =
        Array.isArray(navigator.languages) && navigator.languages.length > 0
          ? navigator.languages
          : [navigator.language];
      for (var i = 0; i < navLangs.length; i++) {
        var nl = String(navLangs[i] || '').toLowerCase();
        if (nl.indexOf('zh') === 0) {
          resolvedLang = 'zh-CN';
          break;
        }
        if (nl.indexOf('en') === 0) {
          resolvedLang = 'en';
          break;
        }
      }
    }
    root.lang = resolvedLang;
    root.setAttribute('lang', resolvedLang);
  } catch (e) {}
})();
