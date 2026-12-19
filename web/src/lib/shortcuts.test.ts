import { afterEach, describe, expect, it, vi } from 'vitest'
import { createShortcutMatcher, findSearchField, isTypingTarget, stepItem, type ShortcutKey } from './shortcuts'

const key = (k: string, extra: Partial<ShortcutKey> = {}): ShortcutKey => ({
  key: k,
  altKey: false,
  ctrlKey: false,
  metaKey: false,
  target: document.body,
  ...extra,
})

describe('createShortcutMatcher', () => {
  it('reads single keys', () => {
    const matcher = createShortcutMatcher()
    expect(matcher.match(key('?'))).toEqual({ action: 'help' })
    expect(matcher.match(key('/'))).toEqual({ action: 'search' })
    expect(matcher.match(key('j'))).toEqual({ action: 'next' })
    expect(matcher.match(key('k'))).toEqual({ action: 'previous' })
    expect(matcher.match(key('x'))).toBeNull()
    expect(matcher.match(key('J'))).toBeNull()
  })

  it('reads "g" then a letter as a sequence', () => {
    const matcher = createShortcutMatcher()
    expect(matcher.match(key('g'), 0)).toEqual({ pending: 'g' })
    expect(matcher.pending).toBe(true)
    expect(matcher.match(key('j'), 500)).toEqual({ action: 'go-jobs' })
    expect(matcher.pending).toBe(false)
    matcher.match(key('g'), 1000)
    expect(matcher.match(key('o'), 1100)).toEqual({ action: 'go-overview' })
    matcher.match(key('g'), 2000)
    expect(matcher.match(key('h'), 2100)).toEqual({ action: 'go-hosts' })
  })

  it('forgets a "g" after the timeout, and treats the next key on its own', () => {
    const matcher = createShortcutMatcher(1500)
    matcher.match(key('g'), 0)
    expect(matcher.match(key('j'), 2000)).toEqual({ action: 'next' })
    matcher.match(key('g'), 3000)
    expect(matcher.match(key('x'), 3100)).toBeNull()
    expect(matcher.match(key('o'), 3200)).toBeNull()
    matcher.match(key('g'), 4000)
    expect(matcher.match(key('?'), 4100)).toEqual({ action: 'help' })
  })

  it('ignores keys with Ctrl, Cmd or Alt, so Ctrl+K and browser shortcuts keep working', () => {
    const matcher = createShortcutMatcher()
    expect(matcher.match(key('k', { ctrlKey: true }))).toBeNull()
    expect(matcher.match(key('k', { metaKey: true }))).toBeNull()
    expect(matcher.match(key('j', { altKey: true }))).toBeNull()
    matcher.match(key('g'))
    expect(matcher.match(key('j', { ctrlKey: true }))).toBeNull()
    expect(matcher.pending).toBe(false)
  })

  it('ignores keys already handled and keys typed during a composition', () => {
    const matcher = createShortcutMatcher()
    expect(matcher.match(key('?', { defaultPrevented: true }))).toBeNull()
    expect(matcher.match(key('j', { isComposing: true }))).toBeNull()
  })

  it('stays out of the way while typing in a field', () => {
    const matcher = createShortcutMatcher()
    const input = document.createElement('input')
    expect(matcher.match(key('j', { target: input }))).toBeNull()
    expect(matcher.match(key('g', { target: input }))).toBeNull()
    expect(matcher.pending).toBe(false)
  })
})

describe('isTypingTarget', () => {
  it('knows fields from other elements', () => {
    const make = (html: string) => {
      const box = document.createElement('div')
      box.innerHTML = html
      return box.firstElementChild!
    }
    expect(isTypingTarget(make('<input>'))).toBe(true)
    expect(isTypingTarget(make('<input type="search">'))).toBe(true)
    expect(isTypingTarget(make('<textarea></textarea>'))).toBe(true)
    expect(isTypingTarget(make('<select></select>'))).toBe(true)
    expect(isTypingTarget(make('<div contenteditable="true"></div>'))).toBe(true)
    expect(isTypingTarget(make('<div contenteditable=""><b>x</b></div>').firstElementChild)).toBe(true)
    expect(isTypingTarget(make('<div role="listbox"><div role="option">x</div></div>').firstElementChild)).toBe(true)
    expect(isTypingTarget(make('<input type="checkbox">'))).toBe(false)
    expect(isTypingTarget(make('<button>Go</button>'))).toBe(false)
    expect(isTypingTarget(make('<a href="/">Home</a>'))).toBe(false)
    expect(isTypingTarget(null)).toBe(false)
    expect(isTypingTarget(window)).toBe(false)
  })
})

describe('stepItem and findSearchField', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  // jsdom has no layout: every element counts as visible unless marked hidden.
  const layout = () =>
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockImplementation(function (this: HTMLElement) {
      return (this.closest('[data-hidden]') ? [] : [{}]) as unknown as DOMRectList
    })

  it('moves to the next and previous visible item, starting from either end', () => {
    layout()
    document.body.innerHTML = `
      <a href="/1" data-shortcut-item>1</a>
      <div data-hidden><a href="/x" data-shortcut-item>hidden</a></div>
      <a href="/2" data-shortcut-item>2</a>
      <a href="/3" data-shortcut-item>3</a>`
    const [one, , two, three] = document.querySelectorAll('a')
    expect(stepItem(document.body, null, 1)).toBe(one)
    expect(stepItem(document.body, null, -1)).toBe(three)
    expect(stepItem(document.body, one!, 1)).toBe(two)
    expect(stepItem(document.body, two!, -1)).toBe(one)
    // The ends stay where they are.
    expect(stepItem(document.body, three!, 1)).toBe(three)
    expect(stepItem(document.body, one!, -1)).toBe(one)
  })

  it('finds nothing in a page without a list or a search field', () => {
    layout()
    document.body.innerHTML = '<p>Nothing here</p>'
    expect(stepItem(document.body, null, 1)).toBeNull()
    expect(findSearchField(document.body)).toBeNull()
  })

  it('finds the first visible search field', () => {
    layout()
    document.body.innerHTML = `
      <div data-hidden><input data-shortcut-search id="a"></div>
      <input data-shortcut-search id="b">`
    expect(findSearchField(document.body)?.id).toBe('b')
  })
})
