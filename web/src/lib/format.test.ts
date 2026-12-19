import { describe, expect, it } from 'vitest'
import { formatBytes, formatDateTime, formatDuration, formatMinutes, formatRelative } from './format'

const nbsp = (s: string) => s.replace(/ /g, '\u00a0')
const norm = (s: string) => s.replace(/[\u00a0\u202f]/g, ' ')

describe('formatDuration', () => {
  it.each([
    [null, '—'],
    [-5, '—'],
    [850, '850 ms'],
    [1234, '1.2 s'],
    [42_000, '42 s'],
    [184_000, '3 min 04 s'],
    [7_500_000, '2 h 05 min'],
    [3 * 86_400_000 + 4 * 3_600_000, '3 d 4 h'],
  ])('formats %s ms in English', (ms, text) => {
    expect(norm(formatDuration(ms, 'en'))).toBe(text)
  })

  it('uses the French decimal separator and day unit', () => {
    expect(norm(formatDuration(1234, 'fr'))).toBe('1,2 s')
    expect(norm(formatDuration(2 * 86_400_000, 'fr'))).toBe('2 j 0 h')
  })

  it('keeps value and unit together', () => {
    expect(formatDuration(850, 'en')).toBe(nbsp('850 ms'))
  })
})

describe('formatRelative', () => {
  const now = new Date('2026-12-18T12:00:00Z')
  const ago = (seconds: number) => new Date(now.getTime() - seconds * 1000)

  it('says "now" for the last few seconds', () => {
    expect(formatRelative(ago(10), 'en', now)).toBe('now')
  })

  it('uses the largest sensible unit', () => {
    expect(norm(formatRelative(ago(5 * 60), 'en', now))).toBe('5 min. ago')
    expect(norm(formatRelative(ago(3 * 3600), 'en', now))).toBe('3 hr. ago')
    expect(formatRelative(ago(26 * 3600), 'en', now)).toBe('yesterday')
    expect(norm(formatRelative(new Date(now.getTime() + 2 * 3600_000), 'en', now))).toBe('in 2 hr.')
  })

  it('speaks French', () => {
    expect(norm(formatRelative(ago(5 * 60), 'fr', now))).toBe('il y a 5 min')
    expect(formatRelative(ago(26 * 3600), 'fr', now)).toBe('hier')
  })
})

describe('formatDateTime', () => {
  it('formats in the given time zone and locale', () => {
    const text = norm(formatDateTime('2026-12-18T02:30:00Z', 'en-GB', 'Europe/Paris'))
    expect(text).toContain('18 Dec 2026')
    expect(text).toContain('03:30:00')
  })
})

describe('formatBytes', () => {
  it.each([
    [512, 'en', '512 B'],
    [2048, 'en', '2 KB'],
    [262_144, 'en', '256 KB'],
    [1_572_864, 'en', '1.5 MB'],
    [1_572_864, 'fr', '1,5 Mo'],
  ] as const)('formats %s bytes (%s)', (bytes, locale, text) => {
    expect(norm(formatBytes(bytes, locale))).toBe(text)
  })
})

describe('formatMinutes', () => {
  it('leaves out the zero parts', () => {
    const n = (s: string) => s.replace(/ /g, ' ')
    expect(n(formatMinutes(0, 'en'))).toBe('0 min')
    expect(n(formatMinutes(30, 'en'))).toBe('30 min')
    expect(n(formatMinutes(120, 'en'))).toBe('2 h')
    expect(n(formatMinutes(150, 'en'))).toBe('2 h 30 min')
    expect(n(formatMinutes(1800, 'fr'))).toBe('1 j 6 h')
    expect(n(formatMinutes(10080, 'en'))).toBe('7 d')
  })
})
