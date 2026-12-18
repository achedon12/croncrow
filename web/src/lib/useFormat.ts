import { useMemo } from 'react'
import { useI18n } from '../i18n/useI18n'
import { formatBytes, formatDateTime, formatPreciseDateTime, formatDuration, formatNumber, formatRelative, formatShortDateTime } from './format'

export function useFormat() {
  const { locale } = useI18n()
  return useMemo(
    () => ({
      relative: (value: string | Date, now?: Date) => formatRelative(value, locale, now),
      dateTime: (value: string | Date, timeZone?: string) => formatDateTime(value, locale, timeZone),
      preciseDateTime: (value: string | Date, timeZone?: string) => formatPreciseDateTime(value, locale, timeZone),
      shortDateTime: (value: string | Date, timeZone?: string) => formatShortDateTime(value, locale, timeZone),
      duration: (ms: number | null | undefined) => formatDuration(ms, locale),
      bytes: (n: number) => formatBytes(n, locale),
      number: (n: number) => formatNumber(n, locale),
    }),
    [locale],
  )
}
