import { Languages, Monitor, Moon, Sun } from 'lucide-react'
import { useId } from 'react'
import { cn } from '../../lib/cn'
import { LOCALES, LOCALE_NAMES, type Locale } from '../../i18n/context'
import { useI18n } from '../../i18n/useI18n'
import { useTheme } from '../../theme/useTheme'
import type { ThemeChoice } from '../../theme/context'

const THEMES: { value: ThemeChoice; icon: typeof Sun }[] = [
  { value: 'light', icon: Sun },
  { value: 'dark', icon: Moon },
  { value: 'system', icon: Monitor },
]

export function ThemeSwitcher({ className }: { className?: string }) {
  const { t } = useI18n()
  const { theme, setTheme } = useTheme()
  return (
    <div role="radiogroup" aria-label={t('prefs.theme')} className={cn('flex rounded-lg bg-subtle p-0.5', className)}>
      {THEMES.map(({ value, icon: Icon }) => {
        const active = theme === value
        return (
          <button
            key={value}
            type="button"
            role="radio"
            aria-checked={active}
            aria-label={t(`prefs.theme.${value}`)}
            title={t(`prefs.theme.${value}`)}
            onClick={() => setTheme(value)}
            onKeyDown={(event) => {
              if (event.key !== 'ArrowRight' && event.key !== 'ArrowLeft') return
              event.preventDefault()
              const index = THEMES.findIndex((item) => item.value === theme)
              const step = event.key === 'ArrowRight' ? 1 : -1
              const next = THEMES[(index + step + THEMES.length) % THEMES.length]!
              setTheme(next.value)
              const group = event.currentTarget.parentElement
              group?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[THEMES.indexOf(next)]?.focus()
            }}
            tabIndex={active ? 0 : -1}
            className={cn(
              'grid h-9 flex-1 place-items-center rounded-md transition-colors duration-150',
              active ? 'bg-surface text-fg shadow-xs' : 'text-muted hover:text-fg',
            )}
          >
            <Icon className="size-4" aria-hidden="true" />
          </button>
        )
      })}
    </div>
  )
}

export function LanguageSwitcher({ className }: { className?: string }) {
  const { t, locale, setLocale } = useI18n()
  const id = useId()
  return (
    <div className={cn('relative', className)}>
      <label htmlFor={id} className="sr-only">
        {t('prefs.language')}
      </label>
      <Languages className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-muted" aria-hidden="true" />
      <select
        id={id}
        value={locale}
        onChange={(event) => setLocale(event.target.value as Locale)}
        className="h-10 w-full appearance-none rounded-lg border border-line bg-surface pl-8 pr-3 text-sm text-fg hover:bg-subtle sm:h-9"
      >
        {LOCALES.map((value) => (
          <option key={value} value={value} lang={value}>
            {LOCALE_NAMES[value]}
          </option>
        ))}
      </select>
    </div>
  )
}
