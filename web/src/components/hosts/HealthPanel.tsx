import { useState, type FormEvent, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { keys, useRecentDeploys } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { useFormat } from '../../lib/useFormat'
import { diskSeries, forecastProjections, meterTone, type Projection } from '../../lib/health'
import { DeployMarks } from '../deploys/DeployMarks'
import type { DeployMarker, DiskForecast, HealthRange, HealthSample, HostDetail, HostHealth } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { Field, FieldActions, Input, Segmented } from '../ui/Form'
import { Callout, ErrorState } from '../ui/States'
import { Skeleton } from '../ui/Skeleton'
import { RelativeTime } from '../ui/RelativeTime'
import { useToast } from '../ui/toast-context'

const RANGES: HealthRange[] = ['24h', '7d', '30d']
const RANGE_HOURS: Record<HealthRange, number> = { '24h': 24, '7d': 7 * 24, '30d': 30 * 24 }
const W = 600
const H = 120
/** Series colours: lines and their legend dots. */
const COLOURS = [
  ['stroke-accent', 'bg-accent'],
  ['stroke-info', 'bg-info'],
  ['stroke-success', 'bg-success'],
  ['stroke-warning', 'bg-warning'],
  ['stroke-fg-2', 'bg-fg-2'],
] as const

interface Series {
  label: string
  values: (number | null)[]
}

/** Lines over time on a shared axis: up to five series, a dashed line for a limit. */
function HealthChart({
  title,
  samples,
  series,
  max,
  limit,
  limitLabel,
  projections = [],
  format,
  markers,
}: {
  title: string
  samples: HealthSample[]
  series: Series[]
  /** The top of the axis (100 for percentages), else the peak. */
  max?: number
  limit?: number | null
  /** What the dashed line stands for, in the legend. */
  limitLabel?: string
  /** Dashed trend lines past the latest sample, in their series' colour. */
  projections?: Projection[]
  format: (v: number) => string
  /** Deployment markers, drawn where they fall within the chart. */
  markers?: DeployMarker[]
}) {
  const { t } = useI18n()
  const f = useFormat()
  const shown = series.filter((s) => s.values.filter((v) => v !== null).length >= 2).slice(0, COLOURS.length)
  if (samples.length < 2 || !shown.length) {
    return (
      <figure className="min-w-0">
        <figcaption className="mb-1.5 text-13 font-medium text-fg">{title}</figcaption>
        <p className="py-6 text-center text-sm text-fg-3">{t('health.notEnough')}</p>
      </figure>
    )
  }
  const times = samples.map((s) => new Date(s.at).getTime())
  const t0 = times[0]!
  const tLast = Math.max(t0 + 1, times[times.length - 1]!)
  const t1 = Math.max(tLast, ...projections.map((p) => p.to.t))
  const peak = Math.max(...shown.flatMap((s) => s.values.filter((v): v is number => v !== null)), limit ?? 0)
  const top = max ?? Math.max(1, peak * 1.15)
  const xt = (t: number) => ((t - t0) / (t1 - t0)) * W
  const x = (i: number) => xt(times[i]!)
  const y = (v: number) => H - (Math.min(v, top) / top) * H
  const path = (values: (number | null)[]) => {
    let d = ''
    let pen = false
    values.forEach((v, i) => {
      if (v === null) {
        pen = false
        return
      }
      d += `${pen ? 'L' : 'M'}${x(i).toFixed(1)} ${y(v).toFixed(1)}`
      pen = true
    })
    return d
  }
  return (
    <figure className="min-w-0">
      <figcaption className="mb-1.5 flex items-baseline justify-between gap-3 text-13">
        <span className="font-medium text-fg">{title}</span>
        <span className="tabular text-xs text-fg-3">{t('trends.peak', { value: format(peak) })}</span>
      </figcaption>
      <div className="relative h-32 rounded-lg border border-border bg-surface-2/40">
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible" aria-hidden="true">
          {limit != null ? (
            <line x1={0} x2={W} y1={y(limit)} y2={y(limit)} className="stroke-danger/70" strokeDasharray="4 4" vectorEffect="non-scaling-stroke" />
          ) : null}
          {shown.map((s, i) => (
            <path key={s.label} d={path(s.values)} fill="none" className={COLOURS[i]![0]} strokeWidth={1.75} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
          ))}
          {t1 > tLast ? <line x1={xt(tLast)} x2={xt(tLast)} y1={0} y2={H} className="stroke-border-strong" strokeDasharray="2 3" vectorEffect="non-scaling-stroke" /> : null}
          {projections.map((p) => {
            const i = shown.findIndex((s) => s.label === p.label)
            if (i < 0) return null
            return (
              <line
                key={p.label}
                data-testid="health-projection"
                x1={xt(p.from.t)}
                y1={y(p.from.v)}
                x2={xt(p.to.t)}
                y2={y(p.to.v)}
                className={COLOURS[i]![0]}
                strokeWidth={1.5}
                strokeDasharray="5 4"
                vectorEffect="non-scaling-stroke"
              />
            )
          })}
        </svg>
        <DeployMarks markers={markers} t0={t0} t1={t1} />
      </div>
      <div className="mt-1 flex justify-between text-xs text-fg-3">
        <span>{f.shortDateTime(samples[0]!.at)}</span>
        <span>{t1 > tLast ? t('forecast.projected', { date: f.shortDateTime(new Date(t1)) }) : f.shortDateTime(samples[samples.length - 1]!.at)}</span>
      </div>
      {shown.length > 1 || limit != null || projections.length ? (
        <ul className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-fg-2">
          {shown.map((s, i) => (
            <li key={s.label} className="flex min-w-0 items-center gap-1.5">
              <span className={cn('size-2 shrink-0 rounded-full', COLOURS[i]![1])} aria-hidden="true" />
              <span className="truncate font-mono" translate="no">
                {s.label}
              </span>
            </li>
          ))}
          {limit != null ? (
            <li className="flex items-center gap-1.5">
              <span className="h-0 w-3 border-t border-dashed border-danger" aria-hidden="true" />
              {limitLabel}
            </li>
          ) : null}
          {projections.length ? (
            <li className="flex items-center gap-1.5">
              <span className="h-0 w-3 border-t border-dashed border-fg-2" aria-hidden="true" />
              {t('forecast.trend')}
            </li>
          ) : null}
        </ul>
      ) : null}
    </figure>
  )
}

/** A labelled bar: how full something is. */
function Meter({
  label,
  percent,
  detail,
  tone,
  mono,
  note,
}: {
  label: string
  percent: number
  detail: string
  tone: 'danger' | 'warning' | 'normal'
  mono?: boolean
  /** A line under the detail (a disk's forecast). */
  note?: ReactNode
}) {
  const f = useFormat()
  return (
    <li className="min-w-0">
      <div className="flex items-baseline justify-between gap-3 text-13">
        <span className={cn('truncate text-fg', mono && 'font-mono')} translate={mono ? 'no' : undefined}>
          {label}
        </span>
        <span className={cn('tabular shrink-0 font-medium', tone === 'danger' ? 'text-danger' : tone === 'warning' ? 'text-warning' : 'text-fg')}>
          {f.percent(percent / 100)}
        </span>
      </div>
      <div
        className="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-3"
        role="meter"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <div
          className={cn('h-full rounded-full', tone === 'danger' ? 'bg-danger' : tone === 'warning' ? 'bg-warning' : 'bg-accent')}
          style={{ width: `${Math.min(100, Math.max(0, percent))}%` }}
        />
      </div>
      <p className="tabular mt-0.5 truncate text-xs text-fg-3">{detail}</p>
      {note}
    </li>
  )
}

/** When a disk will be full, under its meter. */
function ForecastNote({ forecast, days }: { forecast: DiskForecast; days: number | null }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const left = forecast.days_left
  let text: string
  if (forecast.status === 'full') text = t('forecast.full')
  else if (forecast.status === 'unknown') text = t('forecast.unknown')
  else if (forecast.status === 'not_filling') text = t('forecast.notFilling')
  else if (left === null || forecast.full_at === null) text = t('forecast.beyond')
  else if (left < 1) text = t('forecast.lessThanADay', { date: f.shortDateTime(forecast.full_at) })
  else text = tn('forecast.fullIn', Math.round(left), { date: f.shortDateTime(forecast.full_at) })
  const soon = forecast.status === 'full' || (left !== null && left < (days ?? 30))
  const growth = forecast.growth_bytes_per_day
  return (
    <p
      className={cn('tabular mt-0.5 truncate text-xs', forecast.alerting ? 'font-medium text-danger' : soon ? 'text-warning' : 'text-fg-3')}
      data-testid="disk-forecast"
      title={
        forecast.r2 !== null
          ? t('forecast.fit', { r2: forecast.r2.toFixed(2), points: f.number(forecast.points), since: forecast.since ? f.shortDateTime(forecast.since) : '' })
          : undefined
      }
    >
      {text}
      {forecast.status === 'filling' && growth !== null && growth > 0 ? <span className="text-fg-3"> · {t('forecast.perDay', { size: f.bytes(growth) })}</span> : null}
    </p>
  )
}

function Latest({ health, threshold, forecasts, days }: { health: HostHealth; threshold: number | null; forecasts: DiskForecast[]; days: number | null }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const load = [health.load1, health.load5, health.load15]
  const byMount = new Map(forecasts.map((x) => [x.mount, x]))
  return (
    <div className="grid gap-5 md:grid-cols-2">
      <div className="min-w-0">
        <h3 className="mb-2 text-13 font-medium text-fg-2">{t('health.disks')}</h3>
        {health.disks.length ? (
          <ul className="space-y-3" data-testid="health-disks">
            {health.disks.map((d) => (
              <Meter
                key={d.mount}
                mono
                label={d.mount}
                percent={d.used_percent}
                tone={meterTone(d.used_percent, threshold)}
                detail={t('health.diskDetail', { available: f.bytes(d.available_bytes), total: f.bytes(d.total_bytes) })}
                note={byMount.has(d.mount) ? <ForecastNote forecast={byMount.get(d.mount)!} days={days} /> : null}
              />
            ))}
          </ul>
        ) : (
          <p className="text-sm text-fg-3">{t('health.notReported')}</p>
        )}
      </div>
      <div className="min-w-0 space-y-4">
        <div>
          <h3 className="mb-2 text-13 font-medium text-fg-2">{t('health.memory')}</h3>
          {health.memory_percent !== null && health.memory_total_bytes !== null ? (
            <ul className="space-y-3">
              <Meter
                label={t('health.ram')}
                percent={health.memory_percent}
                tone={meterTone(health.memory_percent, 90)}
                detail={t('health.memoryDetail', { available: f.bytes(health.memory_available_bytes ?? 0), total: f.bytes(health.memory_total_bytes) })}
              />
              {health.swap_percent !== null && health.swap_total_bytes ? (
                <Meter
                  label={t('health.swap')}
                  percent={health.swap_percent}
                  tone={meterTone(health.swap_percent, 90)}
                  detail={t('health.memoryDetail', { available: f.bytes(health.swap_free_bytes ?? 0), total: f.bytes(health.swap_total_bytes) })}
                />
              ) : null}
            </ul>
          ) : health.memory_total_bytes !== null ? (
            <p className="text-sm text-fg-2">{t('health.memoryTotal', { total: f.bytes(health.memory_total_bytes) })}</p>
          ) : (
            <p className="text-sm text-fg-3">{t('health.notReported')}</p>
          )}
        </div>
        <div>
          <h3 className="mb-1 text-13 font-medium text-fg-2">{t('health.load')}</h3>
          {load.every((v) => v !== null) ? (
            <p className="text-sm text-fg">
              <span className="tabular font-medium">{load.map((v) => (v as number).toFixed(2)).join(' · ')}</span>
              {health.cpus ? <span className="text-fg-3"> · {tn('health.cpus', health.cpus)}</span> : null}
            </p>
          ) : (
            <p className="text-sm text-fg-3">{t('health.notReported')}</p>
          )}
          {load.every((v) => v !== null) ? <p className="text-xs text-fg-3">{t('health.loadHelp')}</p> : null}
        </div>
      </div>
    </div>
  )
}

/** The disk alert threshold of a host: its team's admins set it. */
function DiskAlertForm({ host }: { host: HostDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const current = host.disk_alert_percent ?? null
  const [value, setValue] = useState(current === null ? '' : String(current))
  const save = useMutation({
    mutationFn: (percent: number | null) => api.updateHost(host.id, { disk_alert_percent: percent }),
    onSuccess: (updated) => {
      queryClient.setQueryData<HostDetail>(keys.host(host.id), (old) =>
        old ? { ...old, disk_alert_percent: updated.disk_alert_percent ?? null, disk_alerting: updated.disk_alerting ?? false } : old,
      )
      void queryClient.invalidateQueries({ queryKey: ['health', host.id] })
      void queryClient.invalidateQueries({ queryKey: keys.hosts })
      setValue(updated.disk_alert_percent == null ? '' : String(updated.disk_alert_percent))
      toast.show(updated.disk_alert_percent == null ? t('health.alertOff') : t('health.alertSaved', { percent: updated.disk_alert_percent }), 'success')
    },
  })
  const n = Number(value)
  const valid = value !== '' && Number.isInteger(n) && n >= 1 && n <= 99
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (valid) save.mutate(n)
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-start gap-3" aria-label={t('health.alertTitle')}>
      <Field
        label={t('health.alertLabel')}
        help={t('health.alertHelp')}
        error={value !== '' && !valid ? t('health.alertInvalid') : save.isError ? errorMessage(save.error, t) : undefined}
        className="w-full max-w-sm"
      >
        <Input type="number" inputMode="numeric" min={1} max={99} step={1} className="tabular w-28" value={value} onChange={(e) => setValue(e.target.value)} placeholder="90" />
      </Field>
      <FieldActions>
        <Button type="submit" variant="primary" disabled={!valid || n === current} loading={save.isPending && save.variables !== null}>
          {t('common.save')}
        </Button>
        {current !== null ? (
          <Button type="button" variant="ghost" onClick={() => save.mutate(null)} loading={save.isPending && save.variables === null}>
            {t('health.alertTurnOff')}
          </Button>
        ) : null}
      </FieldActions>
    </form>
  )
}

/** The disk forecast alert of a host: its team's admins set it. */
function ForecastAlertForm({ host }: { host: HostDetail }) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const current = host.disk_forecast_days ?? null
  const [value, setValue] = useState(current === null ? '' : String(current))
  const save = useMutation({
    mutationFn: (days: number | null) => api.updateHost(host.id, { disk_forecast_days: days }),
    onSuccess: (updated) => {
      queryClient.setQueryData<HostDetail>(keys.host(host.id), (old) => (old ? { ...old, disk_forecast_days: updated.disk_forecast_days ?? null } : old))
      void queryClient.invalidateQueries({ queryKey: ['health', host.id] })
      setValue(updated.disk_forecast_days == null ? '' : String(updated.disk_forecast_days))
      toast.show(updated.disk_forecast_days == null ? t('forecast.alertOff') : tn('forecast.alertSaved', updated.disk_forecast_days), 'success')
    },
  })
  const n = Number(value)
  const valid = value !== '' && Number.isInteger(n) && n >= 1 && n <= 90
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (valid) save.mutate(n)
  }
  return (
    <form onSubmit={submit} className="flex flex-wrap items-start gap-3" aria-label={t('forecast.alertTitle')}>
      <Field
        label={t('forecast.alertLabel')}
        help={t('forecast.alertHelp')}
        error={value !== '' && !valid ? t('forecast.alertInvalid') : save.isError ? errorMessage(save.error, t) : undefined}
        className="w-full max-w-sm"
      >
        <Input type="number" inputMode="numeric" min={1} max={90} step={1} className="tabular w-28" value={value} onChange={(e) => setValue(e.target.value)} placeholder="7" />
      </Field>
      <FieldActions>
        <Button type="submit" variant="primary" disabled={!valid || n === current} loading={save.isPending && save.variables !== null}>
          {t('common.save')}
        </Button>
        {current !== null ? (
          <Button type="button" variant="ghost" onClick={() => save.mutate(null)} loading={save.isPending && save.variables === null}>
            {t('health.alertTurnOff')}
          </Button>
        ) : null}
      </FieldActions>
    </form>
  )
}

/** A host's disk space, memory and load: the latest report, charts over a range, the disk alert and the disk forecast alert. */
export function HealthPanel({ host }: { host: HostDetail }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const isAdmin = useCan(host.team_id, 'admin')
  const [range, setRange] = useState<HealthRange>('24h')
  const reported = !!host.health_at
  const history = useQuery({
    queryKey: ['health', host.id, range],
    queryFn: () => api.hostHealth(host.id, range),
    enabled: reported,
  })
  const threshold = host.disk_alert_percent ?? null
  const data = history.data
  const samples = data?.samples ?? []
  const forecasts = data?.forecasts ?? []
  const forecastDays = host.disk_forecast_days ?? null
  const filling = forecasts.filter((x) => x.alerting).map((x) => x.mount)
  const disks = diskSeries(samples)
  const markers = useRecentDeploys({ host: host.id }, RANGE_HOURS[range], reported).data
  return (
    <Panel
      id="health"
      title={t('health.title')}
      description={reported ? <>{t('health.reported')} <RelativeTime value={host.health_at!} /></> : t('health.lead')}
      icon={<Activity className="size-4" aria-hidden="true" />}
      actions={
        reported ? (
          <Segmented size="sm" label={t('trends.range')} value={range} options={RANGES.map((r) => ({ value: r, label: t(`health.range.${r}`) }))} onChange={setRange} />
        ) : undefined
      }
    >
      <div className="space-y-5">
        {host.disk_alerting && threshold !== null ? (
          <Callout tone="warning" role="status">
            {t('health.alerting', { percent: threshold })}
          </Callout>
        ) : null}
        {filling.length && forecastDays !== null ? (
          <Callout tone="warning" role="status">
            {tn('forecast.alerting', forecastDays, { mounts: filling.join(', ') })}
          </Callout>
        ) : null}
        {!reported ? (
          <div data-testid="health-empty" className="rounded-xl border border-dashed border-border-strong px-4 py-8 text-center">
            <p className="text-sm font-medium text-fg-2">{t('health.noData')}</p>
            <p className="mx-auto mt-1 max-w-prose text-13 text-fg-3">{t('health.noDataHelp')}</p>
          </div>
        ) : history.isPending ? (
          <Skeleton className="h-40" />
        ) : history.isError ? (
          <ErrorState error={history.error} onRetry={() => history.refetch()} />
        ) : (
          <>
            {data!.latest ? <Latest health={data!.latest} threshold={threshold} forecasts={forecasts} days={forecastDays} /> : null}
            <div className="grid gap-5 md:grid-cols-2" data-testid="health-charts">
              <HealthChart
                title={t('health.diskChart')}
                samples={samples}
                series={disks}
                max={100}
                limit={threshold}
                limitLabel={threshold !== null ? t('health.threshold', { percent: threshold }) : undefined}
                projections={forecastProjections(
                  samples,
                  forecasts,
                  disks.map((d) => d.label),
                )}
                format={(v) => f.percent(v / 100)}
                markers={markers}
              />
              <HealthChart
                title={t('health.memoryChart')}
                samples={samples}
                series={[
                  { label: t('health.ram'), values: samples.map((s) => s.memory_percent) },
                  { label: t('health.swap'), values: samples.map((s) => s.swap_percent) },
                ]}
                max={100}
                format={(v) => f.percent(v / 100)}
                markers={markers}
              />
              <HealthChart
                title={t('health.loadChart')}
                samples={samples}
                series={[
                  { label: t('health.load1'), values: samples.map((s) => s.load1) },
                  { label: t('health.load15'), values: samples.map((s) => s.load15) },
                ]}
                limit={data!.latest?.cpus || null}
                limitLabel={data!.latest?.cpus ? tn('health.cpus', data!.latest.cpus) : undefined}
                format={(v) => v.toFixed(2)}
                markers={markers}
              />
            </div>
          </>
        )}
        {isAdmin && !host.ssh ? <DiskAlertForm key={`disk-${threshold ?? 'off'}`} host={host} /> : null}
        {isAdmin && !host.ssh ? <ForecastAlertForm key={`forecast-${forecastDays ?? 'off'}`} host={host} /> : null}
      </div>
    </Panel>
  )
}
