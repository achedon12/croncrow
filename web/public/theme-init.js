// Applies the saved theme and language before the first paint, so nothing flashes.
// Kept as a file because the server's Content-Security-Policy forbids inline scripts.
;(function () {
  try {
    var theme = localStorage.getItem('croncrow.theme') || 'system'
    var dark = theme === 'dark' || (theme === 'system' && matchMedia('(prefers-color-scheme: dark)').matches)
    var root = document.documentElement
    if (dark) root.classList.add('dark')
    root.style.colorScheme = dark ? 'dark' : 'light'
    var meta = document.querySelector('meta[name="theme-color"]')
    if (meta) meta.setAttribute('content', dark ? '#0f1013' : '#f5f5f3')
    var lang = localStorage.getItem('croncrow.locale')
    if (lang) root.lang = lang
  } catch (e) {
    // Storage blocked: the app applies the defaults once loaded.
  }
})()
