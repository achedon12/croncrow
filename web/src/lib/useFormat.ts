import { useMemo } from 'react'
import { useI18n } from '../i18n/useI18n'
import {
  formatBytes,
  formatCountdown,
  formatDateTime,
  formatDay,
  formatDuration,
  formatMinutes,
  formatNumber,
  formatPercent,
  formatPreciseDateTime,
  formatRelative,
  formatShortDateTime,
  formatTime,
} from './format'

export function useFormat() {
  const { locale } = useI18n()
  return useMemo(
    () => ({
      relative: (value: string | Date, now?: Date) => formatRelative(value, locale, now),
      dateTime: (value: string | Date, timeZone?: string) => formatDateTime(value, locale, timeZone),
      preciseDateTime: (value: string | Date, timeZone?: string) => formatPreciseDateTime(value, locale, timeZone),
      shortDateTime: (value: string | Date, timeZone?: string) => formatShortDateTime(value, locale, timeZone),
      duration: (ms: number | null | undefined) => formatDuration(ms, locale),
      minutes: (n: number) => formatMinutes(n, locale),
      bytes: (n: number) => formatBytes(n, locale),
      number: (n: number) => formatNumber(n, locale),
      countdown: (value: string | Date, now?: Date) => formatCountdown(value, locale, now),
      time: (value: string | Date, timeZone?: string) => formatTime(value, locale, timeZone),
      day: (value: string | Date, now?: Date) => formatDay(value, locale, now),
      percent: (ratio: number) => formatPercent(ratio, locale),
    }),
    [locale],
  )
}
