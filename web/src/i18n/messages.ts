import { en, type MessageKey } from './en'
import { isLocale, type Locale, type PluralKey, type Vars } from './context'

type PluralCategory = Intl.LDMLPluralRule
type PluralMessageKey = `${PluralKey}_${PluralCategory}`

/**
 * A language's messages: every English key, except that plural keys follow the
 * language's own plural categories (Polish adds `_few` and `_many`, Japanese
 * only has `_other`).
 */
export type Messages = Record<Exclude<MessageKey, `${PluralKey}_one` | `${PluralKey}_other`>, string> & Partial<Record<PluralMessageKey, string>>

// English ships with the app; the other languages load when chosen.
const LOADERS: Record<Exclude<Locale, 'en'>, () => Promise<Messages>> = {
  fr: () => import('./fr').then((m) => m.fr),
  it: () => import('./it').then((m) => m.it),
  es: () => import('./es').then((m) => m.es),
  de: () => import('./de').then((m) => m.de),
  pt: () => import('./pt').then((m) => m.pt),
  nl: () => import('./nl').then((m) => m.nl),
  pl: () => import('./pl').then((m) => m.pl),
  ja: () => import('./ja').then((m) => m.ja),
  zh: () => import('./zh').then((m) => m.zh),
}

const loaded: Partial<Record<Locale, Messages>> = { en }

function lookup(locale: Locale, key: string): string | undefined {
  return (loaded[locale] as Record<string, string> | undefined)?.[key]
}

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
  return interpolate(lookup(locale, key) ?? en[key] ?? key, vars)
}

/**
 * Picks the plural form the language's rules give for the count (`_one`,
 * `_few`, `_many`…), falling back to `_other`, and formats the count.
 */
export function translatePlural(locale: Locale, key: PluralKey, count: number, vars?: Vars): string {
  const form = new Intl.PluralRules(locale).select(count)
  const formatted = new Intl.NumberFormat(locale).format(count)
  const all = { count: formatted, ...vars }
  const text = lookup(locale, `${key}_${form}`) ?? lookup(locale, `${key}_other`)
  if (text !== undefined) return interpolate(text, all)
  return translate('en', `${key}_${form === 'one' ? 'one' : 'other'}` as MessageKey, all)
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
