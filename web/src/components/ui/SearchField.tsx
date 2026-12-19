import { useEffect, useId, useRef, useState } from 'react'
import { Search } from 'lucide-react'
import { cn } from '../../lib/cn'
import { control } from './Form'

interface SearchFieldProps {
  /** The committed value (from the URL). */
  value: string
  /** Called with the trimmed text, after a short pause in typing. */
  onChange: (value: string) => void
  label: string
  placeholder?: string
  className?: string
  delay?: number
  maxLength?: number
  /** Focus the field when it appears. */
  focusOnMount?: boolean
}

/** A search box that commits what is typed after a pause, and follows the value when it changes elsewhere. */
export function SearchField({ value, onChange, label, placeholder, className, delay = 300, maxLength, focusOnMount }: SearchFieldProps) {
  const id = useId()
  const [text, setText] = useState(value)
  const [prev, setPrev] = useState(value)
  const latest = useRef(onChange)
  useEffect(() => {
    latest.current = onChange
  })
  if (value !== prev) {
    setPrev(value)
    setText(value)
  }
  useEffect(() => {
    if (text.trim() === value) return
    const timer = window.setTimeout(() => latest.current(text.trim()), delay)
    return () => window.clearTimeout(timer)
  }, [text, value, delay])

  return (
    <div className={cn('relative min-w-0', className)}>
      <label htmlFor={id} className="sr-only">
        {label}
      </label>
      <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-fg-3" aria-hidden="true" />
      <input
        id={id}
        type="search"
        data-shortcut-search=""
        value={text}
        onChange={(event) => setText(event.target.value)}
        onKeyDown={(event) => {
          if (event.key === 'Enter') latest.current(text.trim())
        }}
        placeholder={placeholder}
        maxLength={maxLength}
        autoComplete="off"
        spellCheck={false}
        // eslint-disable-next-line jsx-a11y/no-autofocus
        autoFocus={focusOnMount}
        className={cn(control, 'h-10 pl-9 sm:h-9 pointer-coarse:h-11')}
      />
    </div>
  )
}
