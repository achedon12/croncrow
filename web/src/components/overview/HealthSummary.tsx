import { Link } from 'react-router'
import { CircleAlert, CircleCheck, Server, ServerOff } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import type { MessageKey } from '../../i18n/en'
import type { Host, JobStatus, Overview } from '../../lib/types'
import { JOB_STATUS, toneFill, toneText } from '../ui/status'

const ORDER: { status: JobStatus; label: MessageKey }[] = [
  { status: 'failing', label: 'status.failing' },
  { status: 'missed', label: 'status.missed' },
  { status: 'running', label: 'status.running' },
  { status: 'ok', label: 'status.ok' },
  { status: 'unknown', label: 'status.unknown' },
]

/** The fleet in one sentence, the job statuses as one bar, and the hosts. */
export function HealthSummary({ data, hosts }: { data: Overview; hosts: Host[] | undefined }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const { failing, missed } = data.jobs
  const offline = data.hosts.offline
  const ok = failing + missed + offline === 0
  const total = Math.max(1, data.jobs.total)

  const problems = [
    failing ? tn('health.failing', failing) : null,
    missed ? tn('health.missed', missed) : null,
    offline ? tn('health.offline', offline) : null,
  ].filter((p): p is string => Boolean(p))
  const headline = ok ? t('health.allGood') : problems.join(t('health.join'))
  const HeadIcon = ok ? CircleCheck : CircleAlert

  return (
    <section aria-labelledby="health-title" className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      <div className="grid lg:grid-cols-[minmax(0,1fr)_minmax(0,22rem)] xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]">
        <div className="p-4 sm:p-5">
          <div className="flex items-start gap-3">
            <span
              className={cn(
                'grid size-9 shrink-0 place-items-center rounded-lg',
                ok ? 'bg-success-soft text-success' : 'bg-danger-soft text-danger',
              )}
            >
              <HeadIcon className="size-5" aria-hidden="true" />
            </span>
            <div className="min-w-0">
              <h2 id="health-title" className="text-base font-semibold text-fg sm:text-lg">
                {headline}
              </h2>
              <p className="mt-0.5 text-13 text-fg-3">
                {t('health.scope', { jobs: tn('jobs.count', data.jobs.total), hosts: tn('hosts.count', data.hosts.total) })}
              </p>
            </div>
          </div>

          <div className="mt-5 flex h-2.5 gap-[3px] overflow-hidden rounded-full" aria-hidden="true">
            {ORDER.map(({ status }) =>
              data.jobs[status] ? (
                <span
                  key={status}
                  className={cn('h-full first:rounded-l-full last:rounded-r-full', toneFill[JOB_STATUS[status].tone], status === 'unknown' && 'opacity-40')}
                  style={{ width: `${(data.jobs[status] / total) * 100}%` }}
                />
              ) : null,
            )}
          </div>

          <ul className="mt-3 grid grid-cols-2 gap-x-2 gap-y-1 xs:grid-cols-3 sm:flex sm:flex-wrap sm:gap-x-1">
            {ORDER.map(({ status, label }) => {
              const { icon: Icon, tone } = JOB_STATUS[status]
              const count = data.jobs[status]
              return (
                <li key={status}>
                  <Link
                    to={`/jobs?status=${status}`}
                    className="group -mx-1 flex h-8 items-center gap-1.5 rounded-md px-2 text-13 transition-colors duration-150 hover:bg-surface-2 pointer-coarse:h-10"
                  >
                    <Icon className={cn('size-3.5 shrink-0', count ? toneText[tone] : 'text-fg-3')} aria-hidden="true" />
                    <span className="text-fg-2 group-hover:text-fg">{t(label)}</span>
                    <span className={cn('tabular font-semibold', count && (status === 'failing' || status === 'missed') ? toneText[tone] : 'text-fg')}>
                      {f.number(count)}
                    </span>
                  </Link>
                </li>
              )
            })}
          </ul>
        </div>

        <div className="border-t border-border bg-surface-2/40 p-4 sm:p-5 lg:border-t-0 lg:border-l">
          <div className="flex items-baseline justify-between gap-3">
            <Link to="/hosts" className="text-13 font-medium text-fg-2 hover:text-fg hover:underline">
              {t('overview.hosts')}
            </Link>
            <p className="tabular text-sm text-fg-3">
              <span className={cn('text-2xl font-semibold tracking-tight', offline ? 'text-danger' : 'text-fg')}>{f.number(data.hosts.online)}</span>
              <span className="ml-1">/ {f.number(data.hosts.total)}</span>
              <span className="sr-only"> {t('overview.hostsOnline')}</span>
            </p>
          </div>
          <ul className="mt-3 flex flex-wrap gap-1.5">
            {(hosts ?? []).map((host) => {
              const online = host.status === 'online'
              const Icon = online ? Server : ServerOff
              return (
                <li key={host.id} className="min-w-0">
                  <Link
                    to={`/hosts/${host.id}`}
                    className={cn(
                      'flex h-7 min-w-0 items-center gap-1.5 rounded-md border px-2 text-xs font-medium transition-colors duration-150 pointer-coarse:h-9',
                      online ? 'border-border bg-surface text-fg-2 hover:border-border-strong hover:text-fg' : 'border-danger/35 bg-danger-soft text-danger',
                    )}
                    translate="no"
                  >
                    <Icon className="size-3.5 shrink-0" aria-hidden="true" />
                    <span className="truncate">{host.hostname}</span>
                    {host.failing_count ? (
                      <span className="tabular rounded bg-danger-soft px-1 text-[0.6875rem] text-danger" title={tn('hosts.failingCount', host.failing_count)}>
                        <span aria-hidden="true">{f.number(host.failing_count)}</span>
                        <span className="sr-only">{tn('hosts.failingCount', host.failing_count)}</span>
                      </span>
                    ) : null}
                    <span className="sr-only">{online ? t('host.online') : t('host.offline')}</span>
                  </Link>
                </li>
              )
            })}
          </ul>
        </div>
      </div>
    </section>
  )
}
