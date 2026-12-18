import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Grid3x3 } from 'lucide-react'
import { api } from '../../lib/api'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../ui/Card'
import { Segmented } from '../ui/Form'
import { ErrorState } from '../ui/States'
import { Skeleton } from '../ui/Skeleton'

const RANGES = ['7', '30', '90'] as const
type Range = (typeof RANGES)[number]
const HOURS = Array.from({ length: 24 }, (_, h) => h)

/** A host's failures by weekday and hour: when things break. */
export function HeatmapPanel({ hostId }: { hostId: number }) {
  const { t, tn, locale } = useI18n()
  const [range, setRange] = useState<Range>('30')
  const map = useQuery({ queryKey: ['heatmap', hostId, range], queryFn: () => api.hostHeatmap(hostId, Number(range)) })
  // Monday first, in the interface's language.
  const days = Array.from({ length: 7 }, (_, d) => new Intl.DateTimeFormat(locale, { weekday: 'short', timeZone: 'UTC' }).format(Date.UTC(2024, 0, 1 + d)))
  const data = map.data
  const maxFailed = data ? Math.max(1, ...data.failed.flat()) : 1
  let worst: { day: number; hour: number; n: number } | null = null
  if (data) {
    data.failed.forEach((row, day) =>
      row.forEach((n, hour) => {
        if (n && (!worst || n > worst.n)) worst = { day, hour, n }
      }),
    )
  }
  const totalFailed = data ? data.failed.flat().reduce((a, b) => a + b, 0) : 0
  const w = worst as { day: number; hour: number; n: number } | null
  return (
    <Panel
      id="heatmap"
      title={t('heatmap.title')}
      description={
        data
          ? w
            ? t('heatmap.worst', { day: days[w.day]!, hour: `${String(w.hour).padStart(2, '0')}:00`, count: w.n, zone: data.timezone })
            : t('heatmap.none', { zone: data.timezone })
          : t('heatmap.lead')
      }
      icon={<Grid3x3 className="size-4" aria-hidden="true" />}
      actions={
        <Segmented
          size="sm"
          label={t('trends.range')}
          value={range}
          options={RANGES.map((d) => ({ value: d, label: tn('reports.days', Number(d)) }))}
          onChange={setRange}
        />
      }
    >
      {map.isPending ? (
        <Skeleton className="h-40" />
      ) : map.isError ? (
        <ErrorState error={map.error} onRetry={() => map.refetch()} />
      ) : (
        <div className="scroll-thin overflow-x-auto">
          <table className="w-full min-w-[19rem] table-fixed border-separate border-spacing-px text-xs sm:border-spacing-0.5" aria-label={tn('heatmap.summary', totalFailed)}>
            <thead>
              <tr>
                <th scope="col" className="w-9 sm:w-11" />
                {HOURS.map((h) => (
                  <th key={h} scope="col" className="tabular overflow-visible text-left text-[10px] font-normal whitespace-nowrap text-fg-3 sm:text-xs">
                    <span className={h % 3 ? 'sr-only' : undefined}>{String(h).padStart(2, '0')}</span>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {data!.failed.map((row, day) => (
                <tr key={day}>
                  <th scope="row" className="pr-1.5 text-left font-normal text-fg-3">
                    {days[day]}
                  </th>
                  {row.map((n, hour) => {
                    const runs = data!.runs[day]![hour]!
                    const label = runs ? tn('heatmap.cell', runs, { failed: n }) : t('heatmap.empty')
                    return (
                      <td
                        key={hour}
                        title={`${days[day]} ${String(hour).padStart(2, '0')}:00 · ${label}`}
                        className="h-5 rounded-[2px] bg-surface-2 sm:rounded-[3px]"
                        style={n ? { background: `color-mix(in oklab, var(--danger) ${20 + Math.round((n / maxFailed) * 80)}%, transparent)` } : runs ? { background: 'color-mix(in oklab, var(--success) 18%, transparent)' } : undefined}
                      >
                        <span className="sr-only">{label}</span>
                      </td>
                    )
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  )
}
