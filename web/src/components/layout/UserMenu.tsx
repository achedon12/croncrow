import { Languages, LogOut, Settings } from 'lucide-react'
import { useNavigate } from 'react-router'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useTheme } from '../../theme/useTheme'
import { THEMES, THEME_LABELS } from '../../theme/themes'
import { Menu, MenuItem, MenuLabel, MenuRadio, MenuSeparator } from '../ui/Menu'
import { LOCALE_NAMES } from '../../i18n/context'
import { MODE_ICONS } from './modeIcons'

function initials(email: string | undefined) {
  if (!email) return '·'
  const name = email.split('@')[0] ?? ''
  const parts = name.split(/[._-]+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '') + (parts[1]?.[0] ?? '')).toUpperCase() || name.slice(0, 1).toUpperCase()
}

/** Account, appearance shortcuts and sign-out. */
export function UserMenu({
  email,
  onLogout,
  side = 'bottom',
  align = 'end',
  showEmail,
}: {
  email?: string
  onLogout: () => void
  side?: 'top' | 'bottom'
  align?: 'start' | 'end'
  showEmail?: boolean
}) {
  const { t, locale } = useI18n()
  const { theme, setTheme, mode, setMode } = useTheme()
  const navigate = useNavigate()
  return (
    <Menu
      label={t('nav.account')}
      side={side}
      align={align}
      trigger={({ ref, ...props }) => (
        <button
          ref={ref}
          type="button"
          aria-label={t('nav.account')}
          {...props}
          className={cn(
            'flex items-center gap-2.5 rounded-lg p-1 text-left transition-colors duration-150 hover:bg-surface-2 pointer-coarse:min-h-11',
            showEmail && 'w-full pr-2',
          )}
        >
          <span
            aria-hidden="true"
            className="grid size-7 shrink-0 place-items-center rounded-full bg-accent text-[0.6875rem] font-semibold text-accent-fg"
          >
            {initials(email)}
          </span>
          {showEmail ? (
            <span className="min-w-0 flex-1 truncate text-13 font-medium text-fg" title={email}>
              {email}
            </span>
          ) : null}
        </button>
      )}
    >
      <>
          <div className="px-2.5 pt-1.5 pb-2">
            <p className="text-xs text-fg-3">{t('nav.signedInAs')}</p>
            <p className="truncate text-sm font-medium text-fg" title={email}>
              {email ?? '—'}
            </p>
          </div>
          <MenuSeparator />
          <MenuLabel>{t('prefs.theme')}</MenuLabel>
          <div role="group" aria-label={t('prefs.theme')}>
            {THEMES.map((name) => (
              <MenuRadio
                key={name}
                checked={theme === name}
                onSelect={() => setTheme(name)}
                icon={
                  <span data-theme={name} data-mode="light" aria-hidden="true" className="flex size-4 shrink-0 overflow-hidden rounded-full ring-1 ring-black/10">
                    <span className="w-1/2 bg-fg" />
                    <span className="w-1/2 bg-accent" />
                  </span>
                }
              >
                {THEME_LABELS[name]}
              </MenuRadio>
            ))}
          </div>
          <MenuLabel>{t('prefs.mode')}</MenuLabel>
          <div role="group" aria-label={t('prefs.mode')}>
            {(['light', 'dark', 'system'] as const).map((value) => {
              const Icon = MODE_ICONS[value]
              return (
                <MenuRadio key={value} checked={mode === value} onSelect={() => setMode(value)} icon={<Icon className="size-4 text-fg-3" aria-hidden="true" />}>
                  {t(`prefs.mode.${value}`)}
                </MenuRadio>
              )
            })}
          </div>
          <MenuSeparator />
          <MenuItem
            icon={<Languages className="size-4 text-fg-3" aria-hidden="true" />}
            onSelect={() => navigate('/settings?tab=appearance')}
          >
            <span className="flex items-center justify-between gap-2">
              {t('prefs.language')}
              <span className="text-xs text-fg-3" lang={locale}>
                {LOCALE_NAMES[locale]}
              </span>
            </span>
          </MenuItem>
          <MenuItem
            icon={<Settings className="size-4 text-fg-3" aria-hidden="true" />}
            onSelect={() => navigate('/settings')}
          >
            {t('nav.settings')}
          </MenuItem>
          <MenuSeparator />
          <MenuItem
            icon={<LogOut className="size-4 text-fg-3" aria-hidden="true" />}
            onSelect={onLogout}
          >
            {t('nav.logout')}
          </MenuItem>
      </>
    </Menu>
  )
}
