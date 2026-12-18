import { useRef, type KeyboardEvent } from 'react'
import { Check } from 'lucide-react'
import { cn } from '../../lib/cn'
import { LOCALES, localeOptionLabel, type Locale } from '../../i18n/context'
import { useI18n } from '../../i18n/useI18n'
import { useTheme } from '../../theme/useTheme'
import { THEMES, THEME_LABELS, type ModeChoice, type ThemeName } from '../../theme/themes'
import { Segmented, Select } from '../ui/Form'
import { MODE_ICONS } from './modeIcons'

/** A tiny picture of the interface in a theme; the real tokens apply through data attributes. */
export function ThemePreview({ theme, mode, className }: { theme: ThemeName; mode: 'light' | 'dark'; className?: string }) {
  return (
    <div
      data-theme={theme}
      data-mode={mode}
      aria-hidden="true"
      className={cn('flex overflow-hidden rounded-md border border-border bg-canvas', className)}
    >
      <div className="flex w-[26%] flex-col gap-1 border-r border-border bg-nav p-1.5">
        <span className="mb-0.5 size-2 rounded-full bg-fg" />
        <span className="h-1 w-full rounded-full bg-accent" />
        <span className="h-1 w-4/5 rounded-full bg-fg-3/50" />
        <span className="h-1 w-3/5 rounded-full bg-fg-3/50" />
      </div>
      <div className="flex flex-1 flex-col gap-1.5 p-1.5">
        <span className="h-1.5 w-1/2 rounded-full bg-fg" />
        <div className="flex flex-1 flex-col justify-end gap-1 rounded-[4px] border border-border bg-surface p-1">
          <div className="flex items-end gap-[2px]">
            {[1, 1, 1, 0, 1, 1, 2, 1, 1, 1].map((v, i) => (
              <span
                key={i}
                className={cn('h-2.5 w-[3px] rounded-[1px]', v === 0 ? 'bg-danger' : v === 2 ? 'bg-warning' : 'bg-success')}
              />
            ))}
          </div>
          <span className="h-1 w-3/4 rounded-full bg-fg-3/45" />
        </div>
      </div>
    </div>
  )
}

/** The five themes as previews; a radio group moved with the arrow keys. */
export function ThemePicker({ className }: { className?: string }) {
  const { t } = useI18n()
  const { theme, setTheme, resolved } = useTheme()
  const group = useRef<HTMLDivElement>(null)
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (!['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp'].includes(event.key)) return
    event.preventDefault()
    const step = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : -1
    const next = (THEMES.indexOf(theme) + step + THEMES.length) % THEMES.length
    setTheme(THEMES[next]!)
    group.current?.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus()
  }
  return (
    <div ref={group} role="radiogroup" aria-label={t('prefs.theme')} className={cn('grid grid-cols-2 gap-3 xs:grid-cols-3 md:grid-cols-5', className)}>
      {THEMES.map((name) => {
        const active = name === theme
        return (
          <button
            key={name}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            onClick={() => setTheme(name)}
            onKeyDown={onKeyDown}
            className={cn(
              'group flex flex-col rounded-xl border bg-surface p-2 text-left transition-[border-color,box-shadow] duration-150',
              active ? 'border-accent ring-1 ring-accent' : 'border-border hover:border-border-strong',
            )}
          >
            <ThemePreview theme={name} mode={resolved} className="aspect-[16/10] w-full" />
            <span className="mt-2 flex items-start justify-between gap-2 px-0.5">
              <span className="min-w-0">
                <span className="block text-13 font-medium text-fg">{THEME_LABELS[name]}</span>
                <span className="mt-0.5 block text-xs leading-snug text-pretty text-fg-3">{t(`theme.${name}`)}</span>
              </span>
              <span
                aria-hidden="true"
                className={cn(
                  'mt-0.5 grid size-4 shrink-0 place-items-center rounded-full',
                  active ? 'bg-accent text-accent-fg' : 'border border-border-strong',
                )}
              >
                {active ? <Check className="size-3" strokeWidth={3} /> : null}
              </span>
            </span>
          </button>
        )
      })}
    </div>
  )
}

export function ModePicker({ className, iconOnly, size }: { className?: string; iconOnly?: boolean; size?: 'sm' | 'md' }) {
  const { t } = useI18n()
  const { mode, setMode } = useTheme()
  return (
    <Segmented<ModeChoice>
      label={t('prefs.mode')}
      value={mode}
      onChange={setMode}
      iconOnly={iconOnly}
      size={size}
      className={className}
      options={(['light', 'dark', 'system'] as const).map((value) => ({ value, label: t(`prefs.mode.${value}`), icon: MODE_ICONS[value] }))}
    />
  )
}

export function LanguagePicker({ className, id }: { className?: string; id?: string }) {
  const { t, locale, setLocale } = useI18n()
  return (
    <Select
      id={id}
      aria-label={id ? undefined : t('prefs.language')}
      value={locale}
      onChange={(event) => setLocale(event.target.value as Locale)}
      wrapperClassName={className}
    >
      {LOCALES.map((value) => (
        <option key={value} value={value} lang={value}>
          {localeOptionLabel(value, locale)}
        </option>
      ))}
    </Select>
  )
}
