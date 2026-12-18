// Applies the saved colour theme, light or dark mode and language before the
// first paint, so nothing flashes. Kept as a file because the server's
// Content-Security-Policy forbids inline scripts. Mirrors src/theme/themes.ts.
;(function () {
  var themes = ['crow', 'fjord', 'forest', 'dusk', 'mono']
  var canvas = {
    crow: ['#f4f4f1', '#0c0d10'],
    fjord: ['#f2f5f9', '#090e16'],
    forest: ['#f2f5f1', '#090e0b'],
    dusk: ['#f5f4f8', '#0d0b15'],
    mono: ['#f4f4f4', '#000000'],
  }
  var root = document.documentElement
  var theme = 'crow'
  var mode = 'system'
  try {
    var savedTheme = localStorage.getItem('croncrow.theme')
    var savedMode = localStorage.getItem('croncrow.mode')
    if (themes.indexOf(savedTheme) !== -1) theme = savedTheme
    else if (savedTheme === 'light' || savedTheme === 'dark' || savedTheme === 'system') mode = savedTheme
    if (savedMode === 'light' || savedMode === 'dark' || savedMode === 'system') mode = savedMode
    var lang = localStorage.getItem('croncrow.locale')
    if (lang) root.lang = lang
  } catch (e) {
    // Storage blocked: the defaults apply.
  }
  var dark = mode === 'dark' || (mode === 'system' && window.matchMedia && matchMedia('(prefers-color-scheme: dark)').matches)
  root.setAttribute('data-theme', theme)
  root.setAttribute('data-mode', dark ? 'dark' : 'light')
  root.style.colorScheme = dark ? 'dark' : 'light'
  var meta = document.querySelector('meta[name="theme-color"]')
  if (meta) meta.setAttribute('content', canvas[theme][dark ? 1 : 0])
})()
