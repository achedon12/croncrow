import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { TrendingUp } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { useFormat } from '../../lib/useFormat'
import type { DeployMarker, TrendPoint } from '../../lib/types'
import { useRecentDeploys } from '../../lib/queries'
import { DeployLegend, DeployMarks } from '../deploys/DeployMarks'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../ui/Card'
import { Segmented } from '../ui/Form'
import { ErrorState } from '../ui/States'
import { Skeleton } from '../ui/Skeleton'

const RANGES = ['7', '30', '90'] as const
type Range = (typeof RANGES)[number]

const W = 600
const H = 120

interface ChartProps {
  points: TrendPoint[]
  value: (p: TrendPoint) => number | null
  anomaly?: (p: TrendPoint) => '' | 'high' | 'low'
  format: (v: number) => string
  median?: number | null
  title: string
  /** Shown instead of the chart when no point has a value. */
  empty?: string
  /** Deployment markers, drawn where they fall within the chart. */
  markers?: DeployMarker[]
}

const noAnomaly = () => '' as const

/** One series over time: a line, its median dashed, unusual runs as dots. */
export function TrendChart({ points, value, anomaly = noAnomaly, format, median = null, title, empty, markers }: ChartProps) {
  const { t } = useI18n()
  const f = useFormat()
  const values = points.map((p) => ({ p, v: value(p) })).filter((x): x is { p: TrendPoint; v: number } => x.v !== null)
  if (values.length < 2) {
    return (
      <figure className="min-w-0">
        <figcaption className="mb-1.5 text-13 font-medium text-fg">{title}</figcaption>
        <p className="py-6 text-center text-sm text-fg-3">{values.length === 0 && empty ? empty : t('trends.notEnough')}</p>
      </figure>
    )
  }
  const t0 = new Date(values[0]!.p.started_at).getTime()
  const t1 = Math.max(t0 + 1, new Date(values[values.length - 1]!.p.started_at).getTime())
  const max = Math.max(1, ...values.map((x) => x.v)) * 1.1
  const x = (p: TrendPoint) => ((new Date(p.started_at).getTime() - t0) / (t1 - t0)) * 100
  const y = (v: number) => 100 - (v / max) * 100
  const path = values.map(({ p, v }, i) => `${i ? 'L' : 'M'}${((x(p) / 100) * W).toFixed(1)} ${((y(v) / 100) * H).toFixed(1)}`).join('')
  const marked = values.filter(({ p }) => anomaly(p))
  return (
    <figure className="min-w-0">
      <figcaption className="mb-1.5 flex items-baseline justify-between gap-3 text-13">
        <span className="font-medium text-fg">{title}</span>
        <span className="tabular text-xs text-fg-3">{t('trends.peak', { value: format(max / 1.1) })}</span>
      </figcaption>
      <div className="relative h-32 rounded-lg border border-border bg-surface-2/40">
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible" aria-hidden="true">
          {median !== null ? (
            <line x1={0} x2={W} y1={(y(median) / 100) * H} y2={(y(median) / 100) * H} className="stroke-fg-3/50" strokeDasharray="4 4" vectorEffect="non-scaling-stroke" />
          ) : null}
          <path d={path} fill="none" className="stroke-accent" strokeWidth={1.75} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
        </svg>
        {marked.map(({ p, v }) => (
          <span
            key={p.run_id}
            title={`${f.shortDateTime(p.started_at)} · ${format(v)} · ${t(anomaly(p) === 'high' ? 'trends.high' : 'trends.low')}`}
            className={cn(
              'absolute size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-surface',
              anomaly(p) === 'high' ? 'bg-danger' : 'bg-warning',
            )}
            style={{ left: `${x(p)}%`, top: `${y(v)}%` }}
          />
        ))}
        <DeployMarks markers={markers} t0={t0} t1={t1} />
      </div>
      <div className="mt-1 flex justify-between text-xs text-fg-3">
        <span>{f.shortDateTime(values[0]!.p.started_at)}</span>
        <span>{f.shortDateTime(values[values.length - 1]!.p.started_at)}</span>
      </div>
      {marked.length ? (
        <ul className="sr-only">
          {marked.map(({ p, v }) => (
            <li key={p.run_id}>
              {f.shortDateTime(p.started_at)}: {format(v)}, {t(anomaly(p) === 'high' ? 'trends.high' : 'trends.low')}
            </li>
          ))}
        </ul>
      ) : null}
    </figure>
  )
}

/** A job's durations and output sizes over 7, 30 or 90 days, with the unusual runs marked. */
export function TrendsPanel({ jobId }: { jobId: number }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const [range, setRange] = useState<Range>('30')
  const trend = useQuery({ queryKey: ['trends', jobId, range], queryFn: () => api.jobTrends(jobId, Number(range)) })
  const deploys = useRecentDeploys({ job: jobId }, Number(range) * 24)
  const data = trend.data
  return (
    <Panel
      id="trends"
      title={t('trends.title')}
      description={data ? (data.anomalies ? tn('trends.anomalies', data.anomalies) : t('trends.noAnomaly')) : t('trends.lead')}
      icon={<TrendingUp className="size-4" aria-hidden="true" />}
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
      ) : (
        <div className="space-y-5">
          <div className="grid gap-5 md:grid-cols-2">
            <TrendChart
              title={t('trends.duration')}
              points={data!.points}
              value={(p) => p.duration_ms}
              anomaly={(p) => p.duration_anomaly}
              format={(v) => f.duration(v)}
              median={data!.duration_median_ms}
              markers={deploys.data}
            />
            <TrendChart
              title={t('trends.output')}
              points={data!.points}
              value={(p) => (p.status === 'missed' ? null : p.output_bytes)}
              anomaly={(p) => p.output_anomaly}
              format={(v) => f.bytes(v)}
              median={data!.output_median_bytes}
              markers={deploys.data}
            />
          </div>
          <p className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-3">
            <span className="flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-danger" aria-hidden="true" />
              {t('trends.high')}
            </span>
            <span className="flex items-center gap-1.5">
              <span className="size-2 rounded-full bg-warning" aria-hidden="true" />
              {t('trends.low')}
            </span>
            <span className="flex items-center gap-1.5">
              <span className="h-px w-4 border-t border-dashed border-fg-3" aria-hidden="true" />
              {t('trends.median')}
            </span>
            {deploys.data?.length ? <DeployLegend /> : null}
          </p>
        </div>
      )}
    </Panel>
  )
}
