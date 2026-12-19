import { useEffect, useRef } from 'react'
import { NavLink, useLocation } from 'react-router'
import { Ellipsis, LogOut, X } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { BOTTOM_ITEMS, MORE_ITEMS, visibleItems } from './nav'
import { useAttention } from './useAttention'
import { ModePicker } from './Appearance'
import { useCanAny, useIsAdmin } from '../../lib/session'
import { IconButton } from '../ui/Button'

/** The phone and tablet navigation: four destinations and "More" at the bottom of the screen. */
export function BottomNav({ onMore, moreOpen }: { onMore: () => void; moreOpen: boolean }) {
  const { t } = useI18n()
  const attention = useAttention()
  const location = useLocation()
  const inMore = MORE_ITEMS.some((item) => location.pathname.startsWith(item.to))
  const itemClass = (active: boolean) =>
    cn(
      'relative flex h-14 flex-1 flex-col items-center justify-center gap-1 text-[0.6875rem] font-medium transition-colors duration-150',
      active ? 'text-fg' : 'text-fg-3 hover:text-fg-2',
    )
  return (
    <nav
      data-chrome=""
      aria-label={t('nav.main')}
      className="fixed inset-x-0 bottom-0 z-30 border-t border-border bg-nav/95 pb-[env(safe-area-inset-bottom)] backdrop-blur supports-[backdrop-filter]:bg-nav/85 lg:hidden"
    >
      <ul className="mx-auto flex max-w-xl">
        {BOTTOM_ITEMS.map((item) => {
          const Icon = item.icon
          const count = item.badge ? attention[item.badge] : 0
          return (
            <li key={item.to} className="flex flex-1">
              <NavLink to={item.to} end={item.end} className={({ isActive }) => itemClass(isActive)}>
                {({ isActive }) => (
                  <>
                    <span aria-hidden="true" className={cn('absolute top-0 h-0.5 w-8 rounded-full', isActive ? 'bg-accent' : 'bg-transparent')} />
                    <span className="relative">
                      <Icon className="size-5" aria-hidden="true" strokeWidth={isActive ? 2.25 : 1.9} />
                      {count ? <span aria-hidden="true" className="absolute -right-1 -top-0.5 size-2 rounded-full bg-danger ring-2 ring-nav" /> : null}
                    </span>
                    <span className="max-w-full truncate px-1">{t(item.label)}</span>
                  </>
                )}
              </NavLink>
            </li>
          )
        })}
        <li className="flex flex-1">
          <button type="button" onClick={onMore} aria-expanded={moreOpen} aria-controls="more-nav" className={itemClass(inMore || moreOpen)}>
            <span aria-hidden="true" className={cn('absolute top-0 h-0.5 w-8 rounded-full', inMore ? 'bg-accent' : 'bg-transparent')} />
            <Ellipsis className="size-5" aria-hidden="true" />
            <span>{t('nav.more')}</span>
          </button>
        </li>
      </ul>
    </nav>
  )
}

/** "More": the configuration pages and quick preferences, in a bottom sheet. */
export function MoreSheet({
  open,
  onClose,
  email,
  onLogout,
}: {
  open: boolean
  onClose: () => void
  email?: string
  onLogout: () => void
}) {
  const isAdmin = useIsAdmin()
  const isTeamAdmin = useCanAny('admin')
  const ref = useRef<HTMLDialogElement>(null)
  const { t } = useI18n()

  useEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    if (open && !dialog.open) dialog.showModal?.()
    if (!open && dialog.open) dialog.close?.()
  }, [open])

  return (
    // A click on the backdrop closes the sheet; Escape is handled natively by <dialog>.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-noninteractive-element-interactions
    <dialog
      ref={ref}
      id="more-nav"
      aria-label={t('nav.more')}
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      onClick={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
      className="m-0 mt-auto w-full max-w-none rounded-t-2xl border border-border bg-surface p-0 text-fg shadow-lg overscroll-contain open:flex open:flex-col motion-safe:open:animate-[sheet-up_220ms_var(--ease-out-soft)] lg:hidden"
    >
      {open ? (
        <div className="px-4 pt-2 pb-[max(1rem,env(safe-area-inset-bottom))]">
          <div aria-hidden="true" className="mx-auto mb-2 h-1 w-10 rounded-full bg-border-strong" />
          <div className="flex items-center justify-between gap-3 pb-2">
            <div className="min-w-0">
              <p className="text-xs text-fg-3">{t('nav.signedInAs')}</p>
              <p className="truncate text-sm font-medium text-fg">{email ?? '—'}</p>
            </div>
            <IconButton label={t('nav.close')} onClick={onClose} className="-mr-1.5">
              <X className="size-5" aria-hidden="true" />
            </IconButton>
          </div>
          <nav aria-label={t('nav.configuration')}>
            <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border">
              {visibleItems(MORE_ITEMS, isAdmin, isTeamAdmin).map((item) => {
                const Icon = item.icon
                return (
                  <li key={item.to}>
                    <NavLink
                      to={item.to}
                      onClick={onClose}
                      className={({ isActive }) =>
                        cn('flex h-12 items-center gap-3 px-4 text-sm font-medium', isActive ? 'bg-accent-soft text-fg' : 'text-fg hover:bg-surface-2')
                      }
                    >
                      <Icon className="size-[1.125rem] text-fg-3" aria-hidden="true" />
                      {t(item.label)}
                    </NavLink>
                  </li>
                )
              })}
            </ul>
          </nav>
          <div className="mt-4 flex items-center justify-between gap-3">
            <span className="text-sm text-fg-2">{t('prefs.mode')}</span>
            <ModePicker iconOnly />
          </div>
          <button
            type="button"
            onClick={() => {
              onClose()
              onLogout()
            }}
            className="mt-4 flex h-11 w-full items-center justify-center gap-2 rounded-lg border border-border text-sm font-medium text-fg hover:bg-surface-2"
          >
            <LogOut className="size-4 text-fg-3" aria-hidden="true" />
            {t('nav.logout')}
          </button>
        </div>
      ) : null}
    </dialog>
  )
}
