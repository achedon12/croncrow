/** Apple keyboards show ⌘ where others show Ctrl. */
export function isApple() {
  return typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/.test(navigator.platform || navigator.userAgent)
}
