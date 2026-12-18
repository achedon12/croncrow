import { beforeAll, describe, expect, it } from 'vitest'
import { en } from './en'
import { LOCALES, LOCALE_NAMES, localeOptionLabel } from './context'
import { fr } from './fr'
import { it as itMessages } from './it'
import { es } from './es'
import { de } from './de'
import { pt } from './pt'
import { nl } from './nl'
import { detectLocale, interpolate, loadLocale, translate, translatePlural, type Messages } from './messages'
import type { Locale } from './context'

const MESSAGES: Record<Locale, Messages> = { en, fr, it: itMessages, es, de, pt, nl }

beforeAll(async () => {
  await Promise.all(LOCALES.map((locale) => loadLocale(locale)))
})

const placeholders = (text: string) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort()

// Every source file, as text, to check that the keys used in the code exist.
const sources = import.meta.glob<string>(['../**/*.{ts,tsx}', '!../**/*.test.{ts,tsx}'], {
  query: '?raw',
  import: 'default',
  eager: true,
})

describe('message catalogs', () => {
  const others = LOCALES.filter((locale) => locale !== 'en')

  it.each(others)('%s has exactly the English keys', (locale) => {
    expect(Object.keys(MESSAGES[locale]).sort()).toEqual(Object.keys(en).sort())
  })

  it.each(LOCALES)('%s has no empty message', (locale) => {
    for (const [key, text] of Object.entries(MESSAGES[locale])) expect(text.trim(), key).not.toBe('')
  })

  it.each(others)('%s uses the same placeholders as English', (locale) => {
    for (const key of Object.keys(en) as (keyof typeof en)[]) {
      expect(placeholders(MESSAGES[locale][key]), `${locale} ${key}`).toEqual(placeholders(en[key]))
    }
  })

  it.each(others)('%s is translated, not copied from English', (locale) => {
    const same = (Object.keys(en) as (keyof typeof en)[]).filter((key) => MESSAGES[locale][key] === en[key])
    // Product names, protocol names and a few loanwords stay the same; whole sentences must not.
    expect(same.filter((key) => en[key].split(' ').length > 3)).toEqual([])
  })

  it.each(LOCALES)('%s uses typographic apostrophes and ellipses', (locale) => {
    for (const [key, text] of Object.entries(MESSAGES[locale])) {
      expect(text, `${locale} ${key}`).not.toMatch(/\w'\w|\.\.\./)
    }
  })

  it('puts a no-break space before French double punctuation', () => {
    for (const [key, text] of Object.entries(MESSAGES.fr)) {
      expect(text, key).not.toMatch(/ [:;!?](\s|$)/)
    }
  })

  it('define both plural forms', () => {
    for (const key of Object.keys(en)) {
      if (key.endsWith('_one')) expect(Object.keys(en), key).toContain(key.replace(/_one$/, '_other'))
    }
  })

  it('contain every key used in the code', () => {
    const used = new Set<string>()
    expect(Object.keys(sources).length).toBeGreaterThan(20)
    for (const text of Object.values(sources)) {
      for (const m of text.matchAll(/\bt\(\s*'([a-zA-Z][\w.-]*)'/g)) used.add(m[1]!)
      for (const m of text.matchAll(/\btn\(\s*'([a-zA-Z][\w.-]*)'/g)) used.add(`${m[1]}_one`)
    }
    const missing = [...used].filter((key) => !(key in en))
    expect(missing).toEqual([])
  })
})

describe('translate', () => {
  it('interpolates variables and leaves unknown ones', () => {
    expect(interpolate('Hello {name}, {missing}', { name: 'Ada' })).toBe('Hello Ada, {missing}')
    expect(translate('fr', 'host.deleteTitle', { hostname: 'db-1' })).toBe('Retirer db-1\u00a0?')
  })

  it('picks plural forms per language', () => {
    expect(translatePlural('en', 'jobs.count', 1)).toBe('1 job')
    expect(translatePlural('en', 'jobs.count', 0)).toBe('0 jobs')
    expect(translatePlural('fr', 'jobs.count', 0)).toBe('0 tâche')
    expect(translatePlural('fr', 'jobs.count', 1200)).toBe('1\u202f200 tâches')
    expect(translatePlural('de', 'jobs.count', 1200)).toBe('1.200 Jobs')
    expect(translatePlural('pt', 'hosts.count', 0)).toMatch(/^0 /)
  })
})

describe('language names', () => {
  it('shows each language in its own name, and in the current one', () => {
    expect(LOCALE_NAMES).toMatchObject({ en: 'English', fr: 'Français', de: 'Deutsch', nl: 'Nederlands' })
    expect(localeOptionLabel('it', 'fr')).toBe('Italiano (italien)')
    expect(localeOptionLabel('fr', 'fr')).toBe('Français')
  })
})

describe('detectLocale', () => {
  it('prefers the saved choice, then the browser languages', () => {
    localStorage.setItem('croncrow.locale', 'fr')
    expect(detectLocale()).toBe('fr')
    localStorage.clear()
    const languages = Object.getOwnPropertyDescriptor(Navigator.prototype, 'languages')
    Object.defineProperty(navigator, 'languages', { value: ['sv-SE', 'fr-CA'], configurable: true })
    expect(detectLocale()).toBe('fr')
    Object.defineProperty(navigator, 'languages', { value: ['de-DE'], configurable: true })
    expect(detectLocale()).toBe('de')
    Object.defineProperty(navigator, 'languages', { value: ['ja-JP', 'pt-BR'], configurable: true })
    expect(detectLocale()).toBe('pt')
    Object.defineProperty(navigator, 'languages', { value: ['ja-JP'], configurable: true })
    expect(detectLocale()).toBe('en')
    if (languages) Object.defineProperty(navigator, 'languages', languages)
  })
})
