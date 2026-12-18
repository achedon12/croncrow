import { useEffect, useRef, type ReactNode } from 'react'
import { X } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { IconButton } from '../ui/Button'
import { Wordmark } from '../Logo'

/** The navigation on small screens: a modal sheet from the left, built on <dialog>. */
export function MobileDrawer({ open, onClose, children }: { open: boolean; onClose: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const { t } = useI18n()

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) dialog.showModal?.()
    if (!open && dialog.open) dialog.close?.()
  }, [open])

  return (
    // A click on the backdrop closes the dialog; Escape is handled natively by <dialog>.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={ref}
      id="mobile-nav"
      aria-label={t('nav.main')}
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
      className="m-0 h-dvh max-h-none w-[min(20rem,86vw)] max-w-none border-r border-line bg-surface p-0 text-fg shadow-2xl overscroll-contain open:flex open:flex-col motion-safe:open:animate-[drawer-in_180ms_ease-out]"
    >
      {open ? (
        <>
          <div className="flex h-14 shrink-0 items-center justify-between border-b border-line px-4 pt-[env(safe-area-inset-top)]">
            <Wordmark />
            <IconButton label={t('nav.close')} onClick={onClose} className="-mr-2">
              <X className="size-5" aria-hidden="true" />
            </IconButton>
          </div>
          <div className="flex min-h-0 flex-1 flex-col justify-between overflow-y-auto px-3 py-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
            {children}
          </div>
        </>
      ) : null}
    </dialog>
  )
}
