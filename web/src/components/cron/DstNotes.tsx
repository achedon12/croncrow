import { useI18n } from '../../i18n/useI18n'
import type { CronDst } from '../../lib/cron'

/** "02:30 (UTC+01:00)": a run's wall-clock time (with its seconds when it has some) and offset, from its RFC 3339 time. */
const timeWithOffset = (time: string) =>
  `${time.slice(17, 19) === '00' ? time.slice(11, 16) : time.slice(11, 19)} (UTC${time.endsWith('Z') ? '' : time.slice(-6)})`

/** What the coming daylight-saving changes do to the runs, in words. */
export function DstNotes({ changes, timezone }: { changes: CronDst[]; timezone: string }) {
  const { t, tn, locale } = useI18n()
  if (!changes.length) return <p className="text-sm text-pretty text-fg-3">{t('cron.dst.none', { timezone })}</p>
  const list = (items: string[], count: number) => {
    const text = new Intl.ListFormat(locale, { type: 'conjunction' }).format(items)
    return count > items.length ? `${text}…` : text
  }
  return (
    <ul className="space-y-3">
      {changes.map((c) => {
        const [y, m, d] = c.date.split('-').map(Number)
        const date = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' }).format(
          Date.UTC(y ?? 2000, (m ?? 1) - 1, d ?? 1),
        )
        const vars = { date, timezone, from: c.from, to: c.to, before: c.offset_before, after: c.offset_after }
        return (
          <li key={c.at} className="rounded-lg border border-warning/30 bg-warning-soft px-3.5 py-3 text-sm text-fg">
            <p className="font-medium text-pretty">{t(c.forward ? 'cron.dst.forward' : 'cron.dst.back', vars)}</p>
            <ul className="mt-1.5 space-y-1 text-13 text-pretty text-fg-2">
              {c.skipped_count ? <li>{tn('cron.dst.skipped', c.skipped_count, { times: list(c.skipped, c.skipped_count) })}</li> : null}
              {c.twice_count ? <li>{tn('cron.dst.twice', c.twice_count, { times: list(c.twice, c.twice_count) })}</li> : null}
              {c.once_count ? (
                <li>{tn('cron.dst.once', c.once_count, { times: list(c.once.map((r) => timeWithOffset(r.time)), c.once_count) })}</li>
              ) : null}
            </ul>
          </li>
        )
      })}
    </ul>
  )
}
