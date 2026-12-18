import { en, type MessageKey } from './en'
import { fr } from './fr'
import type { Locale, PluralKey, Vars } from './context'

export const MESSAGES: Record<Locale, Record<MessageKey, string>> = { en, fr }
const STORAGE_KEY = 'croncrow.locale'

export function interpolate(template: string, vars?: Vars): string {
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (match, name: string) => (name in vars ? String(vars[name]) : match))
}

export function translate(locale: Locale, key: MessageKey, vars?: Vars): string {
  return interpolate(MESSAGES[locale][key] ?? MESSAGES.en[key] ?? key, vars)
}

export function translatePlural(locale: Locale, key: PluralKey, count: number, vars?: Vars): string {
  const form = new Intl.PluralRules(locale).select(count) === 'one' ? 'one' : 'other'
  const formatted = new Intl.NumberFormat(locale).format(count)
  return translate(locale, `${key}_${form}` as MessageKey, { count: formatted, ...vars })
}

/** The saved choice, else the first supported browser language, else English. */
export function detectLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'en' || saved === 'fr') return saved
  } catch {
    // Storage blocked: fall through to the browser languages.
  }
  const languages = typeof navigator === 'undefined' ? [] : (navigator.languages ?? [navigator.language])
  for (const language of languages) {
    const base = language?.toLowerCase().split('-')[0]
    if (base === 'fr' || base === 'en') return base
  }
  return 'en'
}

export function saveLocale(locale: Locale) {
  try {
    localStorage.setItem(STORAGE_KEY, locale)
  } catch {
    // Not persisted; the choice still applies to this visit.
  }
}
