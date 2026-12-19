import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { createShortcutMatcher, findSearchField, GO_KEYS, SEQUENCE_TIMEOUT, stepItem } from '../../lib/shortcuts'

/** True while a modal (a dialog, the palette, a sheet) has the page. */
const modalOpen = () => document.querySelector('dialog[open]') !== null

/**
 * Listens for the keyboard shortcuts on the whole signed-in app: `?` for the
 * help, `g` then `o`/`j`/`h` to go to a page, `/` to search, `j`/`k` to move in
 * the page's list. `pending` is true while a "g" waits for its second key.
 */
export function useKeyboardShortcuts({ onHelp, onPalette }: { onHelp: () => void; onPalette: () => void }) {
  const navigate = useNavigate()
  const [pending, setPending] = useState(false)
  const matcher = useRef(createShortcutMatcher())
  const handlers = useRef({ onHelp, onPalette, navigate })
  useEffect(() => {
    handlers.current = { onHelp, onPalette, navigate }
  })

  useEffect(() => {
    let timer: number | undefined
    const clearPending = () => {
      window.clearTimeout(timer)
      setPending(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (modalOpen()) {
        matcher.current.reset()
        clearPending()
        return
      }
      const match = matcher.current.match(event)
      if (!match) {
        clearPending()
        return
      }
      event.preventDefault()
      if ('pending' in match) {
        setPending(true)
        window.clearTimeout(timer)
        timer = window.setTimeout(() => {
          matcher.current.reset()
          setPending(false)
        }, SEQUENCE_TIMEOUT)
        return
      }
      clearPending()
      const { onHelp, onPalette, navigate } = handlers.current
      const main = document.getElementById('main') ?? document.body
      switch (match.action) {
        case 'help':
          onHelp()
          break
        case 'search': {
          const field = findSearchField(main)
          if (field) {
            field.focus()
            field.select()
          } else onPalette()
          break
        }
        case 'next':
        case 'previous': {
          const item = stepItem(main, document.activeElement, match.action === 'next' ? 1 : -1)
          item?.focus()
          item?.scrollIntoView?.({ block: 'nearest' })
          break
        }
        default: {
          const go = Object.values(GO_KEYS).find((entry) => entry.action === match.action)
          if (go) navigate(go.to)
        }
      }
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.clearTimeout(timer)
    }
  }, [])

  return { pending }
}
