import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { CalendarOff, CalendarRange, CalendarSync, RadioTower, Server, ServerOff, Snowflake, TriangleAlert } from 'lucide-react'
import { GitHubMark } from '../components/ui/GitHubMark'
import { GitLabMark } from '../components/ui/GitLabMark'
import { GiteaMark } from '../components/ui/GiteaMark'
import { useCalendar } from '../lib/queries'
import { parseTag } from '../lib/filters'
import { TagFilter } from '../components/tags/TagFilter'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useFormat } from '../lib/useFormat'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import { bandBox, bandsOf } from '../lib/holidays'
import type { Calendar, CalendarBand, CalendarHost, CalendarJob } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Panel } from '../components/ui/Card'
import { Badge } from '../components/ui/Badge'
import { ButtonLink } from '../components/ui/Button'
import { Segmented } from '../components/ui/Form'
import { Callout, EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, Skeleton } from '../components/ui/Skeleton'
import { JOB_STATUS, toneFill } from '../components/ui/status'

type Range = '24' | '168'


/** Where a time falls on the track, in percent. */
function position(calendar: Calendar, time: string) {
  const from = new Date(calendar.from).getTime()
  const span = new Date(calendar.to).getTime() - from
  return Math.min(100, Math.max(0, ((new Date(time).getTime() - from) / span) * 100))
}

/** Every third local hour over a day, local midnights over a week. */
function marks(calendar: Calendar, hours: number): number[] {
  const to = new Date(calendar.to).getTime()
  const d = new Date(calendar.from)
  if (hours === 24) d.setHours(d.getHours() + 1, 0, 0, 0)
  else d.setHours(24, 0, 0, 0)
  const out: number[] = []
  for (; d.getTime() < to; hours === 24 ? d.setHours(d.getHours() + 1) : d.setDate(d.getDate() + 1)) {
    if (hours !== 24 || d.getHours() % 3 === 0) out.push(d.getTime())
  }
  return out
}

/** Hour or day marks along the track. */
function Axis({ calendar, hours }: { calendar: Calendar; hours: number }) {
  const f = useFormat()
  return (
    <div aria-hidden="true" className="relative h-5 text-[0.6875rem] text-fg-3">
      {marks(calendar, hours).map((t) => {
        const left = position(calendar, new Date(t).toISOString())
        // Labels too close to an edge would be cut.
        if (left < 4 || left > 95) return null
        return (
          <span key={t} className="tabular absolute top-0 -translate-x-1/2 whitespace-nowrap" style={{ left: `${left}%` }}>
            {hours === 24 ? f.time(new Date(t)) : f.day(new Date(t))}
          </span>
        )
      })}
    </div>
  )
}

function Gridlines({ calendar, hours }: { calendar: Calendar; hours: number }) {
  const lines = marks(calendar, hours)
  return (
    <>
      {lines.map((t) => (
        <span key={t} aria-hidden="true" className="absolute inset-y-0 w-px bg-border/70" style={{ left: `${position(calendar, new Date(t).toISOString())}%` }} />
      ))}
    </>
  )
}

/** Holidays and freeze periods as background bands of a track. */
function Bands({ calendar, bands }: { calendar: Calendar; bands: CalendarBand[] }) {
  return (
    <>
      {bands.map((b) => {
        const box = bandBox(calendar.from, calendar.to, b)
        return (
          <span
            key={`${b.calendar_id}-${b.kind}-${b.start}`}
            aria-hidden="true"
            className={cn(
              'absolute inset-y-0',
              b.kind === 'holiday' ? 'bg-accent/12' : 'bg-[repeating-linear-gradient(135deg,var(--color-info)_0_1px,transparent_1px_6px)] opacity-30',
            )}
            style={{ left: `${box.left}%`, width: `${box.width}%` }}
          />
        )
      })}
    </>
  )
}

function JobTrack({ calendar, job, hours, collisionMinutes }: { calendar: Calendar; job: CalendarJob; hours: number; collisionMinutes: Set<number> }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const tone = JOB_STATUS[job.status].tone
  const next = job.runs[0]
  const skipped = job.skipped ?? []
  const summary = job.frequent
    ? tn('calendar.frequent', job.count)
    : job.runs.length
      ? `${tn('calendar.runs', job.runs.length)} · ${t('calendar.next', { time: f.shortDateTime(next!) })}`
      : t('calendar.none')
  return (
    <li className="grid gap-1.5 px-4 py-2.5 sm:px-5 md:grid-cols-[13rem_minmax(0,1fr)] md:items-center md:gap-4">
      <div className="min-w-0">
        <Link to={`/jobs/${job.id}`} className="block truncate text-sm font-medium text-fg hover:underline" translate="no">
          {job.label}
        </Link>
        <p className="truncate text-xs text-fg-3">
          {summary}
          {job.next_only ? ` · ${t('calendar.nextOnly')}` : ''}
          {skipped.length ? ` · ${tn('holidays.skippedRuns', skipped.length)}` : ''}
        </p>
      </div>
      <div className="relative h-6 overflow-hidden rounded-md bg-surface-2/70" aria-hidden="true">
        <Bands calendar={calendar} bands={bandsOf(calendar, job)} />
        <Gridlines calendar={calendar} hours={hours} />
        {skipped.map((run) => (
          <span
            key={`skipped-${run}`}
            title={`${f.shortDateTime(run)} · ${t('holidays.skippedRun')}`}
            className="absolute top-1/2 size-2.5 -translate-x-1/2 -translate-y-1/2 rounded-full border border-fg-3 bg-surface"
            style={{ left: `${position(calendar, run)}%` }}
          />
        ))}
        {job.frequent ? (
          <span className="absolute inset-y-2 inset-x-0 rounded-full bg-[repeating-linear-gradient(90deg,var(--fg-3)_0_2px,transparent_2px_6px)] opacity-40" />
        ) : (
          job.runs.map((run) => {
            const collides = collisionMinutes.has(Math.floor(new Date(run).getTime() / 60_000))
            return (
              <span
                key={run}
                title={f.shortDateTime(run)}
                className={cn(
                  'absolute top-1/2 -translate-x-1/2 -translate-y-1/2 rounded-full',
                  collides ? 'size-3 bg-warning ring-2 ring-warning/30' : cn('size-2.5', toneFill[tone]),
                )}
                style={{ left: `${position(calendar, run)}%` }}
              />
            )
          })
        )}
      </div>
    </li>
  )
}

/** The holidays and freeze periods of the visible calendars over the window, in words. */
function HolidaysPanel({ bands }: { bands: CalendarBand[] }) {
  const { t } = useI18n()
  const f = useFormat()
  return (
    <Panel id="holidays" title={t('holidays.onCalendar')} description={t('holidays.onCalendarLead')} icon={<CalendarOff className="size-4" aria-hidden="true" />}>
      <ul className="space-y-1.5 text-13">
        {bands.map((b) => {
          const Icon = b.kind === 'holiday' ? CalendarOff : Snowflake
          return (
            <li key={`${b.calendar_id}-${b.kind}-${b.start}`} className="flex min-w-0 flex-wrap items-center gap-x-2">
              <Icon className={cn('size-3.5 shrink-0', b.kind === 'holiday' ? 'text-accent' : 'text-info')} aria-hidden="true" />
              <span className="font-medium text-fg">{b.label}</span>
              <span className="tabular text-fg-3">
                {f.shortDateTime(b.start)} – {f.shortDateTime(b.end)}
              </span>
              <Link to={`/holidays/${b.calendar_id}`} className="text-fg-3 hover:underline">
                {b.calendar}
              </Link>
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}

function HostCalendar({ calendar, host, hours }: { calendar: Calendar; host: CalendarHost; hours: number }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const label = new Map(host.jobs.map((j) => [j.id, j.label]))
  const minutes = new Set(host.collisions.map((c) => Math.floor(new Date(c.at).getTime() / 60_000)))
  const Icon = host.push ? RadioTower : host.github ? GitHubMark : host.gitlab ? GitLabMark : host.gitea ? GiteaMark : host.offline ? ServerOff : Server
  return (
    <Panel
      id={`host-${host.id}`}
      title={
        host.push ? (
          t('checks.title')
        ) : (
          <Link to={host.github ? '/github' : host.gitlab ? '/gitlab' : host.gitea ? '/gitea' : `/hosts/${host.id}`} className="hover:underline" translate="no">
            {host.hostname}
          </Link>
        )
      }
      description={tn('hosts.jobCount', host.jobs.length)}
      icon={<Icon className="size-4" aria-hidden="true" />}
      actions={
        host.collisions.length ? (
          <Badge tone="warning" icon={TriangleAlert}>
            {tn('calendar.collisions', host.collisions.length)}
          </Badge>
        ) : null
      }
      bodyClassName="p-0 sm:p-0"
    >
      <div className="hidden px-4 pt-3 sm:px-5 md:grid md:grid-cols-[13rem_minmax(0,1fr)] md:gap-4">
        <span />
        <Axis calendar={calendar} hours={hours} />
      </div>
      <ul className="divide-y divide-border/60 pb-1">
        {host.jobs.map((job) => (
          <JobTrack key={job.id} calendar={calendar} job={job} hours={hours} collisionMinutes={minutes} />
        ))}
      </ul>
      {host.collisions.length ? (
        <div className="border-t border-border px-4 py-3.5 sm:px-5">
          <h3 className="text-xs font-medium text-fg-3">{t('calendar.collisionsTitle')}</h3>
          <ul className="mt-2 space-y-1.5 text-13">
            {host.collisions.slice(0, 8).map((c) => (
              <li key={c.at} className="flex min-w-0 flex-wrap gap-x-2">
                <time dateTime={c.at} className="tabular font-medium text-fg">
                  {f.shortDateTime(c.at)}
                </time>
                <span className="min-w-0 text-fg-3">
                  {tn('calendar.together', c.jobs.length)}: <span translate="no">{c.jobs.map((id) => label.get(id)).join(', ')}</span>
                </span>
              </li>
            ))}
          </ul>
          <p className="mt-2.5 text-13 text-fg-3">{t('calendar.spreadHint')}</p>
        </div>
      ) : null}
    </Panel>
  )
}

export function CalendarPage() {
  const { t } = useI18n()
  useDocumentTitle(t('calendar.title'))
  const [range, setRange] = useState<Range>('24')
  const hours = Number(range) as 24 | 168
  const [params, setParams] = useSearchParams()
  const tag = parseTag(params)
  const calendar = useCalendar(hours, tag)
  const total = calendar.data?.hosts.reduce((n, h) => n + h.collisions.length, 0) ?? 0
  return (
    <>
      <PageHeader
        title={t('calendar.title')}
        lead={t('calendar.lead')}
        actions={
          <>
            <ButtonLink to="/settings?tab=account#ical-feeds" size="sm" icon={<CalendarSync className="size-4" aria-hidden="true" />}>
              {t('ical.subscribe')}
            </ButtonLink>
            <Segmented<Range>
              label={t('calendar.range')}
              value={range}
              onChange={setRange}
              options={[
                { value: '24', label: t('calendar.next24h') },
                { value: '168', label: t('calendar.next7d') },
              ]}
            />
          </>
        }
      />
      <TagFilter value={tag} onChange={(next) => setParams(next ? { tag: next } : {}, { replace: true })} className="mb-4" />
      {calendar.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <Skeleton className="h-64 rounded-xl" />
        </LoadingRegion>
      ) : calendar.isError ? (
        <ErrorState error={calendar.error} onRetry={() => calendar.refetch()} />
      ) : calendar.data.hosts.length === 0 ? (
        <Panel title={t('calendar.title')} icon={<CalendarRange className="size-4" aria-hidden="true" />}>
          <EmptyState icon={CalendarRange} title={t('calendar.emptyTitle')} body={t('calendar.emptyBody')} />
        </Panel>
      ) : (
        <div className="space-y-5">
          {total ? <Callout tone="warning">{t('calendar.collisionsLead')}</Callout> : null}
          {calendar.data.truncated ? <Callout>{t('calendar.truncated')}</Callout> : null}
          {calendar.data.holidays?.length ? <HolidaysPanel bands={calendar.data.holidays} /> : null}
          {calendar.data.hosts.map((host) => (
            <HostCalendar key={`${host.push}-${host.id}`} calendar={calendar.data} host={host} hours={hours} />
          ))}
          <p className="px-1 text-xs text-fg-3">{t('calendar.localTime')}</p>
        </div>
      )}
    </>
  )
}
