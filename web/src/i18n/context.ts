import { createContext } from 'react'
import type { MessageKey } from './en'

export type Locale = 'en' | 'fr'
export const LOCALES: Locale[] = ['en', 'fr']
export const LOCALE_NAMES: Record<Locale, string> = { en: 'English', fr: 'Français' }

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
