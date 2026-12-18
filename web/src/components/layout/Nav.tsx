import { Bell, KeyRound, LayoutDashboard, ListChecks, LogOut, Send, Server, Settings, type LucideIcon } from 'lucide-react'
import { NavLink } from 'react-router'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { MessageKey } from '../../i18n/en'
import { Button } from '../ui/Button'
import { LanguageSwitcher, ThemeSwitcher } from './Preferences'

interface Item {
  to: string
  label: MessageKey
  icon: LucideIcon
  end?: boolean
}

const GROUPS: { label: MessageKey; items: Item[] }[] = [
  {
    label: 'nav.monitoring',
    items: [
      { to: '/', label: 'nav.overview', icon: LayoutDashboard, end: true },
      { to: '/hosts', label: 'nav.hosts', icon: Server },
      { to: '/jobs', label: 'nav.jobs', icon: ListChecks },
      { to: '/alerts', label: 'nav.alerts', icon: Bell },
    ],
  },
  {
    label: 'nav.configuration',
    items: [
      { to: '/notifications', label: 'nav.notifications', icon: Send },
      { to: '/agents', label: 'nav.agents', icon: KeyRound },
      { to: '/settings', label: 'nav.settings', icon: Settings },
    ],
  },
]

export function NavLinks({ onNavigate }: { onNavigate?: () => void }) {
  const { t } = useI18n()
  return (
    <nav aria-label={t('nav.main')} className="space-y-6">
      {GROUPS.map((group) => (
        <div key={group.label}>
          <p className="px-3 pb-1.5 text-[0.6875rem] font-semibold uppercase tracking-[0.08em] text-muted">
            {t(group.label)}
          </p>
          <ul className="space-y-0.5">
            {group.items.map(({ to, label, icon: Icon, end }) => (
              <li key={to}>
                <NavLink
                  to={to}
                  end={end}
                  onClick={onNavigate}
                  className={({ isActive }) =>
                    cn(
                      'group relative flex h-10 items-center gap-3 rounded-lg px-3 text-sm font-medium transition-colors duration-150',
                      isActive ? 'bg-subtle text-fg' : 'text-muted hover:bg-subtle/70 hover:text-fg',
                    )
                  }
                >
                  {({ isActive }) => (
                    <>
                      <span
                        aria-hidden="true"
                        className={cn(
                          'absolute inset-y-2 left-0 w-[3px] rounded-full',
                          isActive ? 'bg-accent' : 'bg-transparent',
                        )}
                      />
                      <Icon
                        className={cn('size-[1.125rem]', isActive ? 'text-fg' : 'text-muted group-hover:text-fg')}
                        aria-hidden="true"
                      />
                      {t(label)}
                    </>
                  )}
                </NavLink>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </nav>
  )
}

export function NavFooter({ email, onLogout, loggingOut }: { email?: string; onLogout: () => void; loggingOut: boolean }) {
  const { t } = useI18n()
  return (
    <div className="space-y-3 border-t border-line pt-4">
      <div className="grid grid-cols-2 gap-2">
        <LanguageSwitcher />
        <ThemeSwitcher />
      </div>
      <div className="flex items-center gap-2 rounded-lg px-1">
        <div className="min-w-0 flex-1">
          <p className="text-xs text-muted">{t('nav.signedInAs')}</p>
          <p className="truncate text-sm font-medium text-fg" title={email}>
            {email ?? '—'}
          </p>
        </div>
        <Button
          variant="ghost"
          size="sm"
          onClick={onLogout}
          loading={loggingOut}
          aria-label={t('nav.logout')}
          title={t('nav.logout')}
          className="px-2.5 text-muted hover:text-fg"
          icon={<LogOut className="size-4" aria-hidden="true" />}
        />
      </div>
    </div>
  )
}
