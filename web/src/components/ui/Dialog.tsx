import { useEffect, useId, useRef, type ReactNode } from 'react'
import { X } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { IconButton } from './Button'

interface DialogProps {
  open: boolean
  onClose: () => void
  title: ReactNode
  description?: ReactNode
  children?: ReactNode
  footer?: ReactNode
  size?: 'sm' | 'md' | 'lg'
  /** Role "alertdialog" for confirmations of destructive actions. */
  alert?: boolean
  icon?: ReactNode
}

const widths = { sm: 'sm:max-w-md', md: 'sm:max-w-lg', lg: 'sm:max-w-2xl' }

/**
 * A modal built on <dialog>: the browser keeps focus inside it, closes it on
 * Escape and gives focus back to the opener. On phones it rises as a sheet.
 */
export function Dialog({ open, onClose, title, description, children, footer, size = 'md', alert, icon }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const descriptionId = useId()
  const { t } = useI18n()

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) {
      if (typeof dialog.showModal === 'function') dialog.showModal()
      else dialog.setAttribute('open', '')
    } else if (!open && dialog.open) {
      if (typeof dialog.close === 'function') dialog.close()
      else dialog.removeAttribute('open')
    }
  }, [open])

  return (
    // A click on the backdrop closes the dialog; Escape is handled natively by <dialog>.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={ref}
      role={alert ? 'alertdialog' : undefined}
      aria-labelledby={titleId}
      aria-describedby={description ? descriptionId : undefined}
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
      className={cn(
        'm-0 mt-auto max-h-[92dvh] w-full max-w-none overflow-hidden rounded-t-2xl border border-border bg-surface p-0 text-fg shadow-lg',
        'motion-safe:open:animate-[sheet-up_200ms_var(--ease-out-soft)] sm:motion-safe:open:animate-[pop-in_160ms_var(--ease-out-soft)]',
        'sm:m-auto sm:rounded-xl',
        'open:flex open:flex-col overscroll-contain',
        widths[size],
      )}
    >
      {open ? (
        <>
          <header className="flex items-start gap-3 px-5 pt-5 pb-1 sm:px-6">
            {icon ? <span className="mt-0.5 shrink-0">{icon}</span> : null}
            <div className="min-w-0 flex-1">
              <h2 id={titleId} className="text-base font-semibold text-fg">
                {title}
              </h2>
              {description ? (
                <div id={descriptionId} className="mt-1.5 text-sm leading-relaxed text-fg-3">
                  {description}
                </div>
              ) : null}
            </div>
            <IconButton label={t('common.close')} size="sm" onClick={onClose} className="-mr-2 -mt-1">
              <X className="size-4" aria-hidden="true" />
            </IconButton>
          </header>
          {children ? <div className="scroll-thin min-h-0 flex-1 overflow-y-auto px-5 py-4 sm:px-6">{children}</div> : <div className="h-3" />}
          {footer ? (
            <footer className="flex flex-col-reverse gap-2 border-t border-border bg-surface-2/60 px-5 py-3.5 pb-[max(0.875rem,env(safe-area-inset-bottom))] sm:flex-row sm:justify-end sm:px-6">
              {footer}
            </footer>
          ) : null}
        </>
      ) : null}
    </dialog>
  )
}
