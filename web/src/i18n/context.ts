import { createContext } from 'react'
import type { MessageKey } from './en'

export const LOCALES = ['en', 'fr', 'it', 'es', 'de', 'pt', 'nl', 'pl', 'ja'] as const
export type Locale = (typeof LOCALES)[number]

/** Each language in its own name, for the language picker. */
export const LOCALE_NAMES: Record<Locale, string> = {
  en: 'English',
  fr: 'Français',
  it: 'Italiano',
  es: 'Español',
  de: 'Deutsch',
  pt: 'Português',
  nl: 'Nederlands',
  pl: 'Polski',
  ja: '日本語',
}

// A fixed table: the language names as written in each language.
const NAMES_IN: Record<Locale, Record<Locale, string>> = {
  en: { en: 'English', fr: 'French', it: 'Italian', es: 'Spanish', de: 'German', pt: 'Portuguese', nl: 'Dutch', pl: 'Polish', ja: 'Japanese' },
  fr: { en: 'anglais', fr: 'français', it: 'italien', es: 'espagnol', de: 'allemand', pt: 'portugais', nl: 'néerlandais', pl: 'polonais', ja: 'japonais' },
  it: { en: 'inglese', fr: 'francese', it: 'italiano', es: 'spagnolo', de: 'tedesco', pt: 'portoghese', nl: 'olandese', pl: 'polacco', ja: 'giapponese' },
  es: { en: 'inglés', fr: 'francés', it: 'italiano', es: 'español', de: 'alemán', pt: 'portugués', nl: 'neerlandés', pl: 'polaco', ja: 'japonés' },
  de: { en: 'Englisch', fr: 'Französisch', it: 'Italienisch', es: 'Spanisch', de: 'Deutsch', pt: 'Portugiesisch', nl: 'Niederländisch', pl: 'Polnisch', ja: 'Japanisch' },
  pt: { en: 'inglês', fr: 'francês', it: 'italiano', es: 'espanhol', de: 'alemão', pt: 'português', nl: 'neerlandês', pl: 'polonês', ja: 'japonês' },
  nl: { en: 'Engels', fr: 'Frans', it: 'Italiaans', es: 'Spaans', de: 'Duits', pt: 'Portugees', nl: 'Nederlands', pl: 'Pools', ja: 'Japans' },
  pl: { en: 'angielski', fr: 'francuski', it: 'włoski', es: 'hiszpański', de: 'niemiecki', pt: 'portugalski', nl: 'niderlandzki', pl: 'polski', ja: 'japoński' },
  ja: { en: '英語', fr: 'フランス語', it: 'イタリア語', es: 'スペイン語', de: 'ドイツ語', pt: 'ポルトガル語', nl: 'オランダ語', pl: 'ポーランド語', ja: '日本語' },
}

/** "Italiano (italien)": findable by whoever speaks it, readable by whoever doesn't. */
export function localeOptionLabel(locale: Locale, inLocale: Locale): string {
  return locale === inLocale ? LOCALE_NAMES[locale] : `${LOCALE_NAMES[locale]} (${NAMES_IN[inLocale][locale]})`
}

export function isLocale(value: unknown): value is Locale {
  return typeof value === 'string' && (LOCALES as readonly string[]).includes(value)
}

export type Vars = Record<string, string | number>

/** Plural keys without their `_one` / `_other` suffix. */
export type PluralKey = MessageKey extends infer K ? (K extends `${infer B}_one` ? B : never) : never

export interface I18n {
  locale: Locale
  setLocale: (locale: Locale) => void
  t: (key: MessageKey, vars?: Vars) => string
  tn: (key: PluralKey, count: number, vars?: Vars) => string
}

export const I18nContext = createContext<I18n | null>(null)
