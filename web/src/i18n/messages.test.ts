import { describe, expect, it } from 'vitest'
import { en } from './en'
import { fr } from './fr'
import { detectLocale, interpolate, translate, translatePlural } from './messages'

const placeholders = (text: string) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort()

// Every source file, as text, to check that the keys used in the code exist.
const sources = import.meta.glob<string>(['../**/*.{ts,tsx}', '!../**/*.test.{ts,tsx}'], {
  query: '?raw',
  import: 'default',
  eager: true,
})

describe('message catalogs', () => {
  it('have the same keys in English and French', () => {
    expect(Object.keys(fr).sort()).toEqual(Object.keys(en).sort())
  })

  it('have no empty message', () => {
    for (const [key, text] of [...Object.entries(en), ...Object.entries(fr)]) {
      expect(text.trim(), key).not.toBe('')
    }
  })

  it('use the same placeholders in both languages', () => {
    for (const key of Object.keys(en) as (keyof typeof en)[]) {
      expect(placeholders(fr[key]), key).toEqual(placeholders(en[key]))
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
  })
})

describe('detectLocale', () => {
  it('prefers the saved choice, then the browser languages', () => {
    localStorage.setItem('croncrow.locale', 'fr')
    expect(detectLocale()).toBe('fr')
    localStorage.clear()
    const languages = Object.getOwnPropertyDescriptor(Navigator.prototype, 'languages')
    Object.defineProperty(navigator, 'languages', { value: ['de-DE', 'fr-CA'], configurable: true })
    expect(detectLocale()).toBe('fr')
    Object.defineProperty(navigator, 'languages', { value: ['de-DE'], configurable: true })
    expect(detectLocale()).toBe('en')
    if (languages) Object.defineProperty(navigator, 'languages', languages)
  })
})
