import { createContext, useContext, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { cn } from '../../lib/cn'

interface MenuProps {
  /** Renders the trigger; spread `props` on a <button>. */
  trigger: (props: {
    id: string
    'aria-haspopup': 'menu'
    'aria-expanded': boolean
    'aria-controls': string
    onClick: () => void
    onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void
    ref: React.RefObject<HTMLButtonElement | null>
  }) => ReactNode
  /** Items; a MenuItem closes the menu after its action. */
  children: ReactNode
  label: string
  align?: 'start' | 'end'
  side?: 'top' | 'bottom'
  className?: string
}

const CloseContext = createContext<() => void>(() => {})

const ITEMS = '[role="menuitem"]:not([aria-disabled="true"]),[role="menuitemradio"]'

/** A menu button: arrow keys move, Escape and outside clicks close, focus goes back to the trigger. */
export function Menu({ trigger, children, label, align = 'end', side = 'bottom', className }: MenuProps) {
  const [open, setOpen] = useState(false)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const id = useId()
  const menuId = `${id}-menu`
  const focusFirst = useRef<'first' | 'last' | null>(null)

  const close = (refocus: boolean | unknown = true) => {
    setOpen(false)
    if (refocus !== false) triggerRef.current?.focus()
  }

  useEffect(() => {
    if (!open) return
    const items = menuRef.current?.querySelectorAll<HTMLElement>(ITEMS)
    if (items?.length) {
      const checked = menuRef.current?.querySelector<HTMLElement>('[aria-checked="true"]')
      const target = focusFirst.current === 'last' ? items[items.length - 1] : (checked ?? items[0])
      target?.focus()
    }
    const onPointer = (event: PointerEvent) => {
      const target = event.target as Node
      if (!menuRef.current?.contains(target) && !triggerRef.current?.contains(target)) setOpen(false)
    }
    document.addEventListener('pointerdown', onPointer)
    return () => document.removeEventListener('pointerdown', onPointer)
  }, [open])

  const onMenuKey = (event: KeyboardEvent<HTMLDivElement>) => {
    const items = Array.from(menuRef.current?.querySelectorAll<HTMLElement>(ITEMS) ?? [])
    const index = items.indexOf(document.activeElement as HTMLElement)
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      close()
    } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      const step = event.key === 'ArrowDown' ? 1 : -1
      items[(index + step + items.length) % items.length]?.focus()
    } else if (event.key === 'Home' || event.key === 'End') {
      event.preventDefault()
      items[event.key === 'Home' ? 0 : items.length - 1]?.focus()
    } else if (event.key === 'Tab') {
      close(false)
    }
  }

  return (
    <div className="relative">
      {trigger({
        id,
        'aria-haspopup': 'menu',
        'aria-expanded': open,
        'aria-controls': menuId,
        onClick: () => {
          focusFirst.current = 'first'
          setOpen((o) => !o)
        },
        onKeyDown: (event) => {
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault()
            focusFirst.current = event.key === 'ArrowUp' ? 'last' : 'first'
            setOpen(true)
          }
        },
        ref: triggerRef,
      })}
      {open ? (
        <div
          ref={menuRef}
          id={menuId}
          role="menu"
          aria-label={label}
          tabIndex={-1}
          onKeyDown={onMenuKey}
          className={cn(
            'scroll-thin absolute z-50 max-h-[min(32rem,80dvh)] w-64 overflow-y-auto rounded-xl border border-border bg-surface p-1.5 text-sm shadow-lg motion-safe:animate-[pop-in_140ms_var(--ease-out-soft)]',
            align === 'end' ? 'right-0' : 'left-0',
            side === 'bottom' ? 'top-full mt-1.5 origin-top' : 'bottom-full mb-1.5 origin-bottom',
            className,
          )}
        >
          <CloseContext.Provider value={close}>{children}</CloseContext.Provider>
        </div>
      ) : null}
    </div>
  )
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <p className="px-2.5 pt-2 pb-1 text-xs font-medium text-fg-3">{children}</p>
}

export function MenuSeparator() {
  return <div role="separator" className="my-1.5 h-px bg-border" />
}

const itemClass =
  'flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-sm text-fg outline-none transition-colors duration-100 hover:bg-surface-2 focus-visible:bg-surface-2 focus-visible:outline-none pointer-coarse:min-h-11'

export function MenuItem({
  children,
  onSelect,
  icon,
  className,
}: {
  children: ReactNode
  onSelect: () => void
  icon?: ReactNode
  className?: string
}) {
  const close = useContext(CloseContext)
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      onClick={() => {
        close()
        onSelect()
      }}
      className={cn(itemClass, className)}
    >
      {icon}
      <span className="min-w-0 flex-1 truncate">{children}</span>
    </button>
  )
}

export function MenuRadio({
  children,
  checked,
  onSelect,
  icon,
  lang,
}: {
  children: ReactNode
  checked: boolean
  onSelect: () => void
  icon?: ReactNode
  lang?: string
}) {
  return (
    <button type="button" role="menuitemradio" aria-checked={checked} tabIndex={-1} onClick={onSelect} className={itemClass} lang={lang}>
      {icon}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      <span aria-hidden="true" className={cn('size-1.5 rounded-full', checked ? 'bg-accent' : 'bg-transparent')} />
    </button>
  )
}
