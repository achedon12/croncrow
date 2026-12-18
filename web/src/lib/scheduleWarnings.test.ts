import { describe, expect, it } from 'vitest'
import { translate } from '../i18n/messages'
import type { Locale } from '../i18n/context'
import { scheduleWarningText, span } from './scheduleWarnings'
import type { ScheduleWarning } from './types'

const text = (w: ScheduleWarning, locale: Locale = 'en') => scheduleWarningText(w, (key, vars) => translate(locale, key, vars), locale)

describe('schedule warnings', () => {
  it('words every code with its parameters', () => {
    expect(text({ code: 'reboot' })).toMatch(/@reboot/)
    expect(text({ code: 'dom_dow_or', day_of_month: '13', day_of_week: 'fri' })).toMatch(/\(13\).*\(fri\).*either one matches/)
    expect(text({ code: 'step_too_large', field: 'hour', step: 25, size: 24, value: 0 })).toBe(
      'A step of 25 hours is longer than a day: steps restart every day, so this only runs in hour 0, once a day.',
    )
    expect(text({ code: 'step_uneven', field: 'minute', step: 7, size: 60, last: 56, gap: 4 })).toMatch(/minute 56 the next one comes 4 minutes later/)
    expect(text({ code: 'step_uneven', field: 'hour', step: 5, size: 24, last: 20, gap: 4 })).toMatch(/hour 20 the next one comes 4 hours later/)
    expect(text({ code: 'step_uneven', field: 'month', step: 5, size: 12, last: 11, gap: 2 })).toMatch(/after November/)
    expect(text({ code: 'step_uneven', field: 'day_of_week', step: 2, size: 7, last: 6, gap: 1 })).toMatch(/after Saturday/)
    expect(text({ code: 'every_minute_in_hour', hours: 1, runs: 60 })).toMatch(/60 times/)
    expect(text({ code: 'date_never', day_of_month: '30', month: '2' })).toMatch(/day 30, month 2/)
    expect(text({ code: 'date_leap_year' })).toMatch(/leap years/)
    expect(text({ code: 'date_skips_months', months: [2, 4, 6] })).toBe('Some of these days don’t exist in every month: it doesn’t run in February, April, and June.')
    expect(text({ code: 'dst_skipped', time: '02:30', date: '2027-03-28', timezone: 'Europe/Paris' })).toMatch(/^02:30 in Europe\/Paris .*March 28, 2027/)
    expect(text({ code: 'dst_repeated', time: '02:30', date: '2027-10-31', timezone: 'Europe/Paris' })).toMatch(/twice/)
    expect(text({ code: 'overlap', median_seconds: 90, interval_seconds: 60 })).toMatch(/take 1\smin 30\ss, longer than the 1 minute between/)
  })

  it('translates, and skips codes it does not know', () => {
    expect(text({ code: 'date_skips_months', months: [2] }, 'fr')).toBe('Certains de ces jours n’existent pas tous les mois : la tâche ne tourne pas en février.')
    expect(text({ code: 'dst_skipped', time: '02:30', date: '2027-03-28', timezone: 'Europe/Paris' }, 'de')).toMatch(/28\. März 2027/)
    expect(text({ code: 'something_new', x: 1 })).toBeNull()
    expect(text({ code: 'step_uneven', field: 'second', step: 7 })).toBeNull()
  })

  it('says round lengths in words', () => {
    expect(span(60, 'en')).toBe('1 minute')
    expect(span(7200, 'en')).toBe('2 hours')
    expect(span(86400, 'fr')).toMatch(/^1\sjour$/)
    expect(span(90, 'en')).toBe('1 min 30 s')
  })
})
