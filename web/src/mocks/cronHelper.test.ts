import { beforeAll, describe, expect, it } from 'vitest'
import { explainCron } from './cronHelper'
import { builderFields, readField, switchMode, writeField } from '../lib/cronBuilder'
import { describeField } from '../lib/cron'
import { loadLocale, translate, translatePlural } from '../i18n/messages'
import type { MessageKey } from '../i18n/en'
import type { PluralKey } from '../i18n/context'

const now = new Date('2027-01-01T12:00:00Z')

// The same cases as internal/cronexpr/explain_test.go and
// internal/api/cronexplain_test.go: the mock answers like the server.
describe('mock GET /api/cron/explain', () => {
  it('computes next runs in the zone, with their UTC time', () => {
    const out = explainCron('30 2 * * *', 'Europe/Paris', 2, now)
    expect(out).toMatchObject({ valid: true, syntax: 'cron', kind: 'fields', expression: '30 2 * * *', timezone: 'Europe/Paris', from: '2027-01-01T12:00:00Z' })
    expect(out.next_runs).toEqual([
      { time: '2027-01-02T02:30:00+01:00', utc: '2027-01-02T01:30:00Z' },
      { time: '2027-01-03T02:30:00+01:00', utc: '2027-01-03T01:30:00Z' },
    ])
    expect(out.fields.map((f) => f.text)).toEqual(['30', '2', '*', '*', '*'])
    expect(out.schedule_warnings.map((w) => w.code)).toEqual(['dst_skipped', 'dst_repeated'])
  })

  it('says what daylight saving does, as Next walks it', () => {
    const [spring, autumn] = explainCron('30 2 * * *', 'Europe/Paris', 1, now).dst
    expect(spring).toMatchObject({ at: '2027-03-28T01:00:00Z', date: '2027-03-28', forward: true, offset_before: '+01:00', offset_after: '+02:00', from: '02:00', to: '03:00', skipped: ['02:30'], skipped_count: 1 })
    expect(autumn).toMatchObject({ at: '2027-10-31T01:00:00Z', date: '2027-10-31', forward: false, twice_count: 0, once_count: 1 })
    expect(autumn!.once).toEqual([{ time: '2027-10-31T02:30:00+01:00', utc: '2027-10-31T01:30:00Z' }])

    const ny = explainCron('30 1 * * *', 'America/New_York', 1, now).dst
    expect(ny).toHaveLength(1)
    expect(ny[0]).toMatchObject({ forward: false, twice: ['01:30'], twice_count: 1, once_count: 0 })
    const every30 = explainCron('*/30 * * * *', 'America/New_York', 1, now).dst
    expect(every30.map((d) => d.skipped.concat(d.twice))).toEqual([['02:00', '02:30'], ['01:00', '01:30']])
    expect(explainCron('*/20 30 2 * * *', 'Europe/Paris', 1, now).dst[0]).toMatchObject({ skipped: ['02:30:00', '02:30:20', '02:30:40'], skipped_count: 3 })
    expect(explainCron('0 12 * * *', 'Europe/Paris', 1, now).dst).toEqual([])
  })

  it('reads macros, go-cron and CRON_TZ', () => {
    expect(explainCron('@DAILY', 'UTC', 1, now)).toMatchObject({ kind: 'macro', macro: '@daily', expanded: '0 0 * * *', next_runs: [{ time: '2027-01-02T00:00:00Z' }] })
    expect(explainCron('@reboot', 'UTC', 3, now)).toMatchObject({ valid: true, kind: 'reboot', next_runs: [], fields: [], schedule_warnings: [{ code: 'reboot' }] })
    const every = explainCron('@every 90m', 'UTC', 2, now)
    expect(every).toMatchObject({ syntax: 'go-cron', kind: 'every', every_seconds: 5400 })
    expect(every.next_runs.map((r) => r.utc)).toEqual(['2027-01-01T13:30:00Z', '2027-01-01T15:00:00Z'])
    const seconds = explainCron('*/10 * * * * ?', 'UTC', 1, now)
    expect(seconds).toMatchObject({ syntax: 'go-cron', schedule_warnings: [] })
    expect(seconds.fields[0]).toMatchObject({ name: 'second', values: [0, 10, 20, 30, 40, 50] })
    expect(seconds.fields[5]).toMatchObject({ text: '?', all: true })
    const zoned = explainCron('CRON_TZ=America/New_York 30 1 * * *', 'UTC', 1, now)
    expect(zoned).toMatchObject({ zone_prefix: 'America/New_York', timezone: 'America/New_York', next_runs: [{ time: '2027-01-02T01:30:00-05:00' }] })
  })

  it('points at parse errors', () => {
    const error = (expr: string) => explainCron(expr, 'UTC', 1, now).error
    expect(error('0 61 * * *')).toMatchObject({ code: 'range', field: 'hour', position: 2, length: 2, text: '61', min: 0, max: 23 })
    expect(error('  */5 1,,2 * * *')).toMatchObject({ code: 'empty_item', field: 'hour', position: 6 })
    expect(error('0 0 * * mon-xyz')).toMatchObject({ code: 'value', field: 'day_of_week', position: 8, text: 'mon-xyz' })
    expect(error('* * * *')).toMatchObject({ code: 'fields', got: 4 })
    expect(error('60 0 * * * *')).toMatchObject({ code: 'range', field: 'second' })
    expect(error('@every soon')).toMatchObject({ code: 'duration' })
    expect(error('@sometimes')).toMatchObject({ code: 'macro', text: '@sometimes' })
    expect(error('CRON_TZ=Nowhere/Land 0 0 * * *')).toMatchObject({ code: 'zone', position: 8, text: 'Nowhere/Land' })
    expect(error('CRON_TZ=UTC 0 x * * *')).toMatchObject({ code: 'value', field: 'hour', position: 14 })
  })
})

describe('cron builder', () => {
  beforeAll(() => loadLocale('pl'))

  it('reads each field into the control that writes it back', () => {
    for (const [text, mode] of [
      ['*', 'every'],
      ['*/15', 'step'],
      ['5', 'at'],
      ['mon', 'at'],
      ['1-5', 'between'],
      ['1,15', 'list'],
      ['0-30/5', 'custom'],
    ] as const) {
      const part = readField(text)
      expect(part.mode, text).toBe(mode)
      expect(writeField(part), text).toBe(text)
    }
    expect(builderFields('@hourly')).toEqual(['0', '*', '*', '*', '*'])
    expect(builderFields('@reboot')).toBeNull()
    expect(builderFields('0 0 * * * *')).toBeNull()
    expect(writeField(switchMode(readField('*'), 'between', 1))).toBe('1-1')
    expect(writeField(switchMode(readField('5'), 'list', 0))).toBe('5')
    expect(writeField(switchMode(readField('5'), 'step', 0))).toBe('*/2')
  })

  it('describes a field in words, in each language', () => {
    const t = (key: MessageKey, vars?: Record<string, string | number>) => translate('en', key, vars)
    const tn = (key: PluralKey, count: number, vars?: Record<string, string | number>) => translatePlural('en', key, count, vars)
    expect(describeField({ name: 'minute', text: '*/15', values: [0, 15, 30, 45], all: false }, t, tn, 'en')).toBe('Every 15 minutes (0, 15, 30, and 45)')
    expect(describeField({ name: 'month', text: '1-3,6', values: [1, 2, 3, 6], all: false }, t, tn, 'en')).toBe('In January–March and June')
    expect(describeField({ name: 'day_of_week', text: '*', values: [0, 1, 2, 3, 4, 5, 6], all: true }, t, tn, 'en')).toBe('Every day of the week')
    const pl = (key: PluralKey, count: number, vars?: Record<string, string | number>) => translatePlural('pl', key, count, vars)
    expect(describeField({ name: 'minute', text: '*/5', values: [0, 5], all: false }, (k, v) => translate('pl', k, v), pl, 'pl')).toMatch(/^Co 5 minut \(/)
  })
})
