import { beforeAll, describe, expect, it } from 'vitest'
import { en } from './en'
import { LOCALES, LOCALE_NAMES, localeOptionLabel } from './context'
import { fr } from './fr'
import { it as itMessages } from './it'
import { es } from './es'
import { de } from './de'
import { pt } from './pt'
import { nl } from './nl'
import { pl } from './pl'
import { ja } from './ja'
import { zh } from './zh'
import { detectLocale, interpolate, loadLocale, translate, translatePlural, type Messages } from './messages'
import type { Locale } from './context'

const MESSAGES: Record<Locale, Messages> = { en, fr, it: itMessages, es, de, pt, nl, pl, ja, zh }

// The plural forms each language writes out. Others the rules know (French
// "many" for millions…) fall back to `_other`.
const PLURAL_FORMS: Record<Locale, Intl.LDMLPluralRule[]> = {
  en: ['one', 'other'],
  fr: ['one', 'other'],
  it: ['one', 'other'],
  es: ['one', 'other'],
  de: ['one', 'other'],
  pt: ['one', 'other'],
  nl: ['one', 'other'],
  pl: ['one', 'few', 'many', 'other'],
  ja: ['other'],
  zh: ['other'],
}

const pluralBases = Object.keys(en)
  .filter((key) => key.endsWith('_one'))
  .map((key) => key.slice(0, -'_one'.length))

/** The keys a language must have: the English ones, with its own plural forms. */
function expectedKeys(locale: Locale): string[] {
  const plural = new Set(pluralBases.flatMap((base) => [`${base}_one`, `${base}_other`]))
  const plain = Object.keys(en).filter((key) => !plural.has(key))
  return [...plain, ...pluralBases.flatMap((base) => PLURAL_FORMS[locale].map((form) => `${base}_${form}`))].sort()
}

/** The English message a key translates: `_few` and `_many` translate `_other`. */
const source = (key: string) => (en as Record<string, string>)[key] ?? (en as Record<string, string>)[key.replace(/_(zero|two|few|many)$/, '_other')]!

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

  it.each(others)('%s has exactly the English keys, with its own plural forms', (locale) => {
    expect(Object.keys(MESSAGES[locale]).sort()).toEqual(expectedKeys(locale))
  })

  it.each(LOCALES)('%s writes out the plural forms its rules use', (locale) => {
    const categories = new Intl.PluralRules(locale).resolvedOptions().pluralCategories
    for (const form of PLURAL_FORMS[locale]) expect(categories).toContain(form)
    expect(PLURAL_FORMS[locale]).toContain('other')
  })

  it.each(LOCALES)('%s has no empty message', (locale) => {
    for (const [key, text] of Object.entries(MESSAGES[locale])) expect(text.trim(), key).not.toBe('')
  })

  it.each(others)('%s uses the same placeholders as English', (locale) => {
    for (const [key, text] of Object.entries(MESSAGES[locale])) {
      expect(placeholders(text), `${locale} ${key}`).toEqual(placeholders(source(key)))
    }
  })

  it.each(others)('%s is translated, not copied from English', (locale) => {
    const same = Object.entries(MESSAGES[locale]).filter(([key, text]) => text === source(key))
    // Product names, protocol names and a few loanwords stay the same; whole sentences must not.
    expect(same.filter(([key]) => source(key).split(' ').length > 3).map(([key]) => key)).toEqual([])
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
    // French says "1 million de tâches"; without a "many" form, the "other" one is used.
    expect(translatePlural('fr', 'jobs.count', 1_000_000)).toBe(`1\u202f000\u202f000 tâches`)
  })

  it('uses the Polish few and many forms', () => {
    const forms = [1, 2, 4, 5, 12, 22, 25, 1.5].map((n) => translatePlural('pl', 'jobs.count', n))
    expect(forms[0]).toBe(translate('pl', 'jobs.count_one', { count: '1' }))
    expect(forms[1]).toBe(pl['jobs.count_few']!.replace('{count}', '2'))
    expect(forms[2]).toBe(pl['jobs.count_few']!.replace('{count}', '4'))
    expect(forms[3]).toBe(pl['jobs.count_many']!.replace('{count}', '5'))
    expect(forms[4]).toBe(pl['jobs.count_many']!.replace('{count}', '12'))
    expect(forms[5]).toBe(pl['jobs.count_few']!.replace('{count}', '22'))
    expect(forms[6]).toBe(pl['jobs.count_many']!.replace('{count}', '25'))
    expect(forms[7]).toBe(pl['jobs.count_other']!.replace('{count}', '1,5'))
  })

  it('uses the single Japanese form for every count', () => {
    expect(translatePlural('ja', 'jobs.count', 1)).toBe(ja['jobs.count_other']!.replace('{count}', '1'))
    expect(translatePlural('ja', 'jobs.count', 3)).toBe(ja['jobs.count_other']!.replace('{count}', '3'))
  })
})

describe('language names', () => {
  it('shows each language in its own name, and in the current one', () => {
    expect(LOCALE_NAMES).toMatchObject({ en: 'English', fr: 'Français', de: 'Deutsch', nl: 'Nederlands', pl: 'Polski', ja: '日本語' })
    expect(localeOptionLabel('ja', 'pl')).toBe('日本語 (japoński)')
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
    Object.defineProperty(navigator, 'languages', { value: ['ko-KR', 'pt-BR'], configurable: true })
    expect(detectLocale()).toBe('pt')
    Object.defineProperty(navigator, 'languages', { value: ['ja-JP', 'en-US'], configurable: true })
    expect(detectLocale()).toBe('ja')
    Object.defineProperty(navigator, 'languages', { value: ['pl'], configurable: true })
    expect(detectLocale()).toBe('pl')
    Object.defineProperty(navigator, 'languages', { value: ['ko-KR'], configurable: true })
    expect(detectLocale()).toBe('en')
    if (languages) Object.defineProperty(navigator, 'languages', languages)
  })
})
