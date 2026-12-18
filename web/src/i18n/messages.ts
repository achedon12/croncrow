import { en, type MessageKey } from './en'
import { isLocale, type Locale, type PluralKey, type Vars } from './context'

export type Messages = Record<MessageKey, string>

// English ships with the app; the other languages load when chosen.
const LOADERS: Record<Exclude<Locale, 'en'>, () => Promise<Messages>> = {
  fr: () => import('./fr').then((m) => m.fr),
  it: () => import('./it').then((m) => m.it),
  es: () => import('./es').then((m) => m.es),
  de: () => import('./de').then((m) => m.de),
  pt: () => import('./pt').then((m) => m.pt),
  nl: () => import('./nl').then((m) => m.nl),
}

const loaded: Partial<Record<Locale, Messages>> = { en }

export function isLoaded(locale: Locale): boolean {
  return Boolean(loaded[locale])
}

/** Fetches the messages of a language once; English is always there. */
export async function loadLocale(locale: Locale): Promise<void> {
  if (loaded[locale] || locale === 'en') return
  loaded[locale] = await LOADERS[locale]()
}
const STORAGE_KEY = 'croncrow.locale'

export function interpolate(template: string, vars?: Vars): string {
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (match, name: string) => (name in vars ? String(vars[name]) : match))
}

export function translate(locale: Locale, key: MessageKey, vars?: Vars): string {
  return interpolate(loaded[locale]?.[key] ?? en[key] ?? key, vars)
}

/** Picks the `_one` or `_other` form with the language's plural rules, and formats the count. */
export function translatePlural(locale: Locale, key: PluralKey, count: number, vars?: Vars): string {
  const form = new Intl.PluralRules(locale).select(count) === 'one' ? 'one' : 'other'
  const formatted = new Intl.NumberFormat(locale).format(count)
  return translate(locale, `${key}_${form}` as MessageKey, { count: formatted, ...vars })
}

/** The saved choice, else the first supported browser language, else English. */
export function detectLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (isLocale(saved)) return saved
  } catch {
    // Storage blocked: fall through to the browser languages.
  }
  const languages = typeof navigator === 'undefined' ? [] : (navigator.languages ?? [navigator.language])
  for (const language of languages) {
    const base = language?.toLowerCase().split('-')[0]
    if (isLocale(base)) return base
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
