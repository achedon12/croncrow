// Single-key shortcuts (and the "g then a letter" sequences), kept apart from
// the DOM so the key handling can be tested on its own.

export type ShortcutAction = 'help' | 'search' | 'next' | 'previous' | 'go-overview' | 'go-jobs' | 'go-hosts'

/** Where each "g then a letter" sequence goes. */
export const GO_KEYS: Record<string, { action: ShortcutAction; to: string }> = {
  o: { action: 'go-overview', to: '/' },
  j: { action: 'go-jobs', to: '/jobs' },
  h: { action: 'go-hosts', to: '/hosts' },
}

const SINGLE_KEYS: Record<string, ShortcutAction> = {
  '?': 'help',
  '/': 'search',
  j: 'next',
  k: 'previous',
}

/** How long the second key of a sequence is awaited. */
export const SEQUENCE_TIMEOUT = 1500

/** What the matcher needs from a keyboard event. */
export interface ShortcutKey {
  key: string
  altKey: boolean
  ctrlKey: boolean
  metaKey: boolean
  isComposing?: boolean
  defaultPrevented?: boolean
  target: EventTarget | null
}

const TEXT_INPUTS = new Set(['', 'text', 'search', 'email', 'password', 'url', 'tel', 'number', 'date', 'datetime-local', 'month', 'week', 'time'])

/** Widgets with their own letter or arrow keys, where a shortcut would get in the way. */
const KEYED_WIDGETS = '[role="combobox"], [role="listbox"], [role="menu"], [role="menubar"], [role="grid"], [role="slider"], [role="spinbutton"]'

/** True while the user types in a field, or works in a widget that reads letters itself. */
export function isTypingTarget(target: EventTarget | null): boolean {
  if (!target || typeof (target as Element).closest !== 'function') return false
  const element = target as HTMLElement
  if (element.isContentEditable || element.closest('[contenteditable]:not([contenteditable="false"])')) return true
  const tag = element.tagName
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true
  if (tag === 'INPUT' && TEXT_INPUTS.has((element as HTMLInputElement).type)) return true
  return element.closest(KEYED_WIDGETS) !== null
}

export type ShortcutMatch = { action: ShortcutAction } | { pending: 'g' } | null

/**
 * Reads keys one at a time and says which shortcut they make, if any. A "g"
 * waits for the next key; anything with Ctrl, Cmd or Alt (Ctrl+K, browser
 * shortcuts) and anything typed in a field is left alone.
 */
export function createShortcutMatcher(timeout = SEQUENCE_TIMEOUT) {
  let pendingSince: number | null = null
  return {
    get pending() {
      return pendingSince !== null
    },
    reset() {
      pendingSince = null
    },
    match(event: ShortcutKey, now = Date.now()): ShortcutMatch {
      if (event.defaultPrevented || event.isComposing || event.ctrlKey || event.metaKey || event.altKey || isTypingTarget(event.target)) {
        pendingSince = null
        return null
      }
      const key = event.key
      if (pendingSince !== null) {
        const fresh = now - pendingSince <= timeout
        pendingSince = null
        const go = GO_KEYS[key]
        if (fresh && go) return { action: go.action }
        // Anything else ends the sequence and counts as a key of its own.
      }
      if (key === 'g') {
        pendingSince = now
        return { pending: 'g' }
      }
      const action = SINGLE_KEYS[key]
      return action ? { action } : null
    },
  }
}

export type ShortcutMatcher = ReturnType<typeof createShortcutMatcher>

const isVisible = (element: HTMLElement) => element.getClientRects().length > 0

/**
 * The item `j` or `k` moves to among the visible `[data-shortcut-item]` of a
 * container: the next or previous one from the focused item, else the first or last.
 */
export function stepItem(container: ParentNode, active: Element | null, direction: 1 | -1): HTMLElement | null {
  const items = [...container.querySelectorAll<HTMLElement>('[data-shortcut-item]')].filter(isVisible)
  if (!items.length) return null
  const current = active ? items.findIndex((item) => item === active || item.contains(active)) : -1
  if (current === -1) return direction === 1 ? items[0]! : items.at(-1)!
  return items[Math.min(items.length - 1, Math.max(0, current + direction))]!
}

/** The page's own search field, the first visible one marked `[data-shortcut-search]`. */
export function findSearchField(container: ParentNode): HTMLInputElement | null {
  return [...container.querySelectorAll<HTMLInputElement>('[data-shortcut-search]')].find(isVisible) ?? null
}
