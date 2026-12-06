// Independent login entry: same preference keys and allowed values as theme.ts.
// Never apply user custom CSS, wallpaper URLs or remote fonts to this page.
(function () {
  const root = document.documentElement;
  const presets = ['jade', 'ocean', 'coral', 'anthropic', 'violet', 'slate', 'forest', 'plum', 'sand', 'ice', 'rose', 'ink'];
  const fonts = ['system', 'yahei', 'pingfang', 'dengxian', 'harmony', 'notoserif', 'songti', 'kaiti', 'segoe', 'consolas', 'cascadia', 'sarasa', 'simhei', 'fangsong', 'aptos'];
  let preference = 'system';
  let appearance = {};
  try {
    const storage = window.localStorage;
    try {
      const parsed = JSON.parse(storage.getItem('pivotflow_appearance') || '{}');
      if (parsed && typeof parsed === 'object') appearance = parsed;
    } catch (_) { /* retain safe defaults */ }
    const valid = function (value) { return ['system', 'light', 'dark'].includes(value); };
    const stored = storage.getItem('pivotflow_theme');
    const legacy = storage.getItem('fusion_theme');
    preference = valid(stored) ? stored : valid(appearance.preference) ? appearance.preference : valid(legacy) ? legacy : 'system';
  } catch (_) { /* storage is optional for appearance */ }
  root.dataset.themePreset = presets.includes(appearance.preset) ? appearance.preset : 'jade';
  root.dataset.themeFont = fonts.includes(appearance.font) ? appearance.font : 'system';
  root.dataset.motion = appearance.motion === 'reduced' ? 'reduced' : 'full';
  const darkMode = window.matchMedia('(prefers-color-scheme: dark)');
  function apply() {
    root.dataset.theme = preference === 'dark' || (preference === 'system' && darkMode.matches) ? 'dark' : 'light';
  }
  apply();
  darkMode.addEventListener('change', apply);
})();
