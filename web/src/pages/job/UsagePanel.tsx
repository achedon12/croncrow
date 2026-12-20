import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Cpu } from 'lucide-react'
import { api } from '../../lib/api'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import type { TrendPoint } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Segmented } from '../../components/ui/Form'
import { ErrorState } from '../../components/ui/States'
import { Skeleton } from '../../components/ui/Skeleton'
import { TrendChart } from '../../components/trends/TrendsPanel'
import { useRecentDeploys } from '../../lib/queries'

const RANGES = ['7', '30', '90'] as const
type Range = (typeof RANGES)[number]

const has = (p: TrendPoint) => p.cpu_ms != null || p.max_rss_bytes != null || p.io_read_bytes != null || p.io_write_bytes != null

/** CPU time, largest memory and storage I/O of a fully tracked job's runs over time. */
export function UsagePanel({ jobId }: { jobId: number }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const [range, setRange] = useState<Range>('30')
  // The same data as the trends: one request for both panels.
  const trend = useQuery({ queryKey: ['trends', jobId, range], queryFn: () => api.jobTrends(jobId, Number(range)) })
  const markers = useRecentDeploys({ job: jobId }, Number(range) * 24).data
  const points = trend.data?.points ?? []
  const measured = points.filter(has).length
  const empty = t('usage.notAvailable')
  return (
    <Panel
      id="usage"
      title={t('usage.title')}
      description={trend.data ? (measured ? tn('usage.measured', measured) : t('usage.lead')) : t('usage.lead')}
      icon={<Cpu className="size-4" aria-hidden="true" />}
      actions={
        <Segmented
          size="sm"
          label={t('trends.range')}
          value={range}
          options={RANGES.map((days) => ({ value: days, label: tn('reports.days', Number(days)) }))}
          onChange={setRange}
        />
      }
    >
      {trend.isPending ? (
        <Skeleton className="h-40" />
      ) : trend.isError ? (
        <ErrorState error={trend.error} onRetry={() => trend.refetch()} />
      ) : measured === 0 ? (
        <div data-testid="usage-empty" className="rounded-xl border border-dashed border-border-strong px-4 py-8 text-center">
          <p className="text-sm font-medium text-fg-2">{t('usage.notAvailable')}</p>
          <p className="mx-auto mt-1 max-w-prose text-13 text-fg-3">{t('usage.notAvailableHelp')}</p>
        </div>
      ) : (
        <div className="grid gap-5 md:grid-cols-2" data-testid="usage-charts">
          <TrendChart title={t('usage.cpu')} points={points} value={(p) => p.cpu_ms ?? null} format={(v) => f.duration(v)} empty={empty} markers={markers} />
          <TrendChart title={t('usage.memory')} points={points} value={(p) => p.max_rss_bytes ?? null} format={(v) => f.bytes(v)} empty={empty} markers={markers} />
          <TrendChart title={t('usage.ioRead')} points={points} value={(p) => p.io_read_bytes ?? null} format={(v) => f.bytes(v)} empty={empty} markers={markers} />
          <TrendChart title={t('usage.ioWrite')} points={points} value={(p) => p.io_write_bytes ?? null} format={(v) => f.bytes(v)} empty={empty} markers={markers} />
        </div>
      )}
    </Panel>
  )
}
