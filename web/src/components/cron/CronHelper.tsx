import { useEffect, useId, useMemo, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { CalendarClock, CircleHelp, ListTree, MoonStar } from 'lucide-react'
import { request } from '../../lib/api'
import { CRON_COUNT, CRON_EXPR_MAX, describeField, type CronError, type CronExplanation } from '../../lib/cron'
import { humanizeSchedule } from '../../lib/schedule'
import { timeZones } from '../../lib/timezones'
import { useFormat } from '../../lib/useFormat'
import { useNow } from '../../lib/now'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { MessageKey } from '../../i18n/en'
import { Panel } from '../ui/Card'
import { CopyButton } from '../ui/CopyButton'
import { Field, Input } from '../ui/Form'
import { Callout, ErrorState } from '../ui/States'
import { Skeleton } from '../ui/Skeleton'
import { Badge } from '../ui/Badge'
import { ScheduleHints } from '../jobs/ScheduleHints'
import { CronBuilder } from './CronBuilder'
import { DstNotes } from './DstNotes'

/** The explanation of an expression, asked once the typing pauses. */
function useCronExplain(expression: string, timezone: string) {
  const [typed, setTyped] = useState({ expression, timezone })
  useEffect(() => {
    const timer = setTimeout(() => setTyped({ expression: expression.trim(), timezone: timezone.trim() }), 300)
    return () => clearTimeout(timer)
  }, [expression, timezone])
  return useQuery({
    queryKey: ['cron-explain', typed.expression, typed.timezone],
    queryFn: () =>
      request<CronExplanation>('GET', '/api/cron/explain', undefined, { expr: typed.expression, tz: typed.timezone, count: CRON_COUNT }),
    enabled: typed.expression !== '',
    placeholderData: keepPreviousData,
    retry: false,
    staleTime: 60_000,
  })
}

/** The expression with the part at fault underlined. */
function ErrorPlace({ expression, error }: { expression: string; error: CronError }) {
  const text = expression.trim()
  if (error.position < 0 || error.position > text.length) return null
  const end = Math.min(text.length, error.position + Math.max(error.length, 1))
  return (
    <code className="mt-2 block overflow-x-auto rounded-md border border-danger/30 bg-surface px-2.5 py-1.5 font-mono text-[0.8125rem] whitespace-pre text-fg" translate="no">
      {text.slice(0, error.position)}
      <mark className="rounded-sm bg-danger-soft px-px text-danger underline decoration-wavy underline-offset-4">{text.slice(error.position, end) || ' '}</mark>
      {text.slice(end)}
    </code>
  )
}

function errorText(error: CronError, t: (key: MessageKey, vars?: Record<string, string | number>) => string): string {
  const field = error.field ? t(`cron.field.${error.field}`) : ''
  const vars = { field, text: error.text, min: error.min, max: error.max, got: error.got }
  switch (error.code) {
    case 'fields':
    case 'macro':
    case 'duration':
    case 'empty_item':
    case 'step':
    case 'value':
    case 'range':
    case 'zone':
      return t(`cron.error.${error.code}`, vars)
  }
  return error.message
}

/** The time of a run in the zone, its offset and its UTC time. */
function RunRow({ time, utc, timezone, first, seconds }: { time: string; utc: string; timezone: string; first: boolean; seconds: boolean }) {
  const { locale } = useI18n()
  const f = useFormat()
  const now = useNow()
  const offset = time.endsWith('Z') ? 'UTC' : `UTC${time.slice(-6)}`
  const format = (zone: string) =>
    new Intl.DateTimeFormat(locale, {
      weekday: 'short',
      day: 'numeric',
      month: 'short',
      year: 'numeric',
      hour: '2-digit',
      minute: '2-digit',
      second: seconds ? '2-digit' : undefined,
      hourCycle: 'h23',
      timeZone: zone,
    }).format(new Date(utc))
  return (
    <li className={cn('flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 px-3 py-2 text-sm', first ? 'bg-accent-soft' : 'bg-surface-2/50')}>
      <span className="min-w-0">
        <time dateTime={time} className={cn('tabular', first ? 'font-medium text-fg' : 'text-fg-2')}>
          {format(timezone)}
        </time>{' '}
        <span className="tabular text-xs text-fg-3">{offset}</span>
      </span>
      <span className="tabular text-xs text-fg-3">
        <time dateTime={utc}>{format('UTC')} UTC</time> · {f.relative(utc, now)}
      </span>
    </li>
  )
}

/** What the helper reads, and what it does not. */
function Syntax() {
  const { t } = useI18n()
  return (
    <details className="group rounded-lg border border-border bg-surface-2/40 px-3.5 py-2.5 text-13 text-fg-2">
      <summary className="flex cursor-pointer items-center gap-2 font-medium text-fg">
        <CircleHelp className="size-4 text-fg-3" aria-hidden="true" />
        {t('cron.syntax.title')}
      </summary>
      <ul className="mt-2.5 list-disc space-y-1.5 pl-5 text-pretty">
        <li>{t('cron.syntax.cron')}</li>
        <li>{t('cron.syntax.macros')}</li>
        <li>{t('cron.syntax.goCron')}</li>
        <li>{t('cron.syntax.unsupported')}</li>
        <li>{t('cron.syntax.otherTypes')}</li>
      </ul>
    </details>
  )
}

interface CronHelperProps {
  expression: string
  timezone: string
  /** Without it the expression is read-only (a job's). */
  onExpressionChange?: (expression: string) => void
  onTimezoneChange: (timezone: string) => void
}

/** The cron expression helper: the expression in words, field by field, its next runs and daylight-saving notes, and a builder. */
export function CronHelper({ expression, timezone, onExpressionChange, onTimezoneChange }: CronHelperProps) {
  const { t, tn, locale } = useI18n()
  const zones = useMemo(() => timeZones(), [])
  const listId = useId()
  const query = useCronExplain(expression, timezone)
  const data = query.data
  const editable = Boolean(onExpressionChange)
  const sentence = data?.valid ? humanizeSchedule(data.expression, data.syntax === 'go-cron' ? 'k8s-cronjob' : 'cron', locale) : null
  // The daylight-saving notes say more than the two hints about it.
  const hints = data?.schedule_warnings.filter((w) => w.code !== 'dst_skipped' && w.code !== 'dst_repeated')
  const seconds = data?.fields.length === 6

  return (
    <div className="space-y-5">
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
        {editable ? (
          <Field label={t('cron.expression')} help={t('cron.expressionHelp')}>
            <Input
              value={expression}
              onChange={(event) => onExpressionChange?.(event.target.value)}
              maxLength={CRON_EXPR_MAX}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              translate="no"
              className="font-mono"
            />
          </Field>
        ) : (
          <div className="space-y-1.5">
            <p className="text-13 font-medium text-fg">{t('cron.expression')}</p>
            <code className="flex h-10 items-center overflow-x-auto rounded-lg border border-border bg-surface-2 px-3 font-mono text-sm whitespace-pre text-fg sm:h-9" translate="no">
              {expression}
            </code>
          </div>
        )}
        <Field label={t('cron.timezone')} help={data?.zone_prefix ? t('cron.zonePrefix', { zone: data.zone_prefix }) : undefined}>
          <Input value={timezone} onChange={(event) => onTimezoneChange(event.target.value)} list={listId} autoComplete="off" spellCheck={false} translate="no" />
        </Field>
        <datalist id={listId}>
          {zones.map((z) => (
            <option key={z} value={z} />
          ))}
        </datalist>
      </div>

      {query.isError ? (
        <ErrorState error={query.error} onRetry={() => query.refetch()} />
      ) : !data ? (
        expression.trim() ? <Skeleton className="h-40 rounded-xl" /> : <Callout>{t('cron.empty')}</Callout>
      ) : (
        <>
          {data.error ? (
            <Callout tone="danger" role="alert">
              <p className="font-medium">{errorText(data.error, t)}</p>
              <ErrorPlace expression={expression} error={data.error} />
            </Callout>
          ) : (
            <section aria-label={t('cron.meaning')} className="rounded-xl border border-border bg-surface px-4 py-4 shadow-xs sm:px-5">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <p className="min-w-0 text-base font-medium text-pretty text-fg">{sentence ?? t('cron.noWords')}</p>
                <CopyButton text={data.expression} size="xs" label={t('cron.copy')} />
              </div>
              <div className="mt-2.5 flex flex-wrap items-center gap-2 text-13 text-fg-3">
                <code className="rounded-md border border-border bg-surface-2 px-2 py-0.5 font-mono text-[0.8125rem] text-fg" translate="no">
                  {data.expression}
                </code>
                {data.macro ? <span>{t('cron.macroOf', { fields: data.expanded })}</span> : null}
                <Badge tone={data.syntax === 'go-cron' ? 'warning' : 'neutral'}>{t(data.syntax === 'go-cron' ? 'cron.syntaxGoCron' : 'cron.syntaxCron')}</Badge>
              </div>
              {data.syntax === 'go-cron' ? <p className="mt-2 text-13 text-pretty text-fg-2">{t('cron.goCronNote')}</p> : null}
              {data.kind === 'reboot' ? <p className="mt-2 text-13 text-pretty text-fg-2">{t('cron.reboot')}</p> : null}
              {data.kind === 'every' ? <p className="mt-2 text-13 text-pretty text-fg-2">{t('cron.every')}</p> : null}
            </section>
          )}

          {data.fields.length ? (
            <Panel id="cron-fields" title={t('cron.fields')} icon={<ListTree className="size-4" aria-hidden="true" />} level={3}>
              <div className="scroll-thin -mx-4 overflow-x-auto sm:-mx-5">
                <table className="w-full min-w-[20rem] text-sm">
                  <thead>
                    <tr className="border-b border-border text-left text-xs text-fg-3">
                      <th scope="col" className="px-4 py-2 font-medium sm:px-5">{t('cron.fieldColumn')}</th>
                      <th scope="col" className="px-2 py-2 font-medium">{t('cron.written')}</th>
                      <th scope="col" className="px-4 py-2 font-medium sm:px-5">{t('cron.means')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.fields.map((field) => (
                      <tr key={field.name} className="border-b border-border last:border-0">
                        <th scope="row" className="px-4 py-2 text-left font-medium text-fg sm:px-5">{t(`cron.field.${field.name}`)}</th>
                        <td className="px-2 py-2">
                          <code className="font-mono text-[0.8125rem] text-fg" translate="no">{field.text}</code>
                        </td>
                        <td className="px-4 py-2 text-fg-2 sm:px-5">{describeField(field, t, tn, locale)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </Panel>
          ) : null}

          {editable ? <CronBuilder expression={expression} onChange={(next) => onExpressionChange?.(next)} /> : null}

          {data.valid && data.kind !== 'reboot' ? (
            <Panel
              id="cron-runs"
              title={t('cron.nextRuns')}
              description={t('cron.nextRunsIn', { timezone: data.timezone })}
              icon={<CalendarClock className="size-4" aria-hidden="true" />}
              level={3}
            >
              {data.next_runs.length ? (
                <ol className={cn('space-y-px overflow-hidden rounded-lg border border-border', query.isPlaceholderData && 'opacity-60')}>
                  {data.next_runs.map((run, index) => (
                    <RunRow key={run.utc} time={run.time} utc={run.utc} timezone={data.timezone} first={index === 0} seconds={seconds} />
                  ))}
                </ol>
              ) : (
                <p className="text-sm text-fg-3">{t('cron.never')}</p>
              )}
            </Panel>
          ) : null}

          {data.valid && data.kind !== 'reboot' && data.kind !== 'every' ? (
            <Panel id="cron-dst" title={t('cron.dst.title')} icon={<MoonStar className="size-4" aria-hidden="true" />} level={3}>
              <DstNotes changes={data.dst} timezone={data.timezone} />
            </Panel>
          ) : null}

          {hints?.length ? <ScheduleHints warnings={hints} /> : null}
        </>
      )}

      <Syntax />
      <p className="text-xs text-pretty text-fg-3">{t('cron.computed')}</p>
    </div>
  )
}
