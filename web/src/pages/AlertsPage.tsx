import { Link, useSearchParams } from 'react-router'
import { BellOff, BookOpen, CircleCheck, ListChecks, RadioTower, Send, Server, Siren, Target } from 'lucide-react'
import { GitHubMark } from '../components/ui/GitHubMark'
import { GitLabMark } from '../components/ui/GitLabMark'
import { GiteaMark } from '../components/ui/GiteaMark'
import { ALERTS_PER_PAGE, useAlerts } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useFormat } from '../lib/useFormat'
import { useNow } from '../lib/now'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { Alert } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { AlertKindBadge, Badge } from '../components/ui/Badge'
import { ALERT_KIND, toneSoft } from '../components/ui/status'
import { ButtonLink } from '../components/ui/Button'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../components/ui/Skeleton'
import { Pagination } from '../components/ui/Pagination'
import { RelativeTime } from '../components/ui/RelativeTime'

function AlertRow({ alert }: { alert: Alert }) {
  const { t } = useI18n()
  const f = useFormat()
  const { icon: Icon, tone } = ALERT_KIND[alert.kind]
  const open = alert.kind !== 'recovered' && !alert.resolved_at
  return (
    <li className="relative flex gap-3 py-4 pr-4 pl-4 sm:gap-4 sm:pr-5 sm:pl-5">
      <span className={cn('relative z-10 mt-0.5 grid size-8 shrink-0 place-items-center rounded-full ring-4 ring-surface', toneSoft[tone])}>
        <Icon className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
          <p className="min-w-0 font-medium text-fg">
            <span translate="no">{alert.title || t(`alerts.kind.${alert.kind}`)}</span>
          </p>
          <time dateTime={alert.created_at} title={f.dateTime(alert.created_at)} className="tabular shrink-0 text-13 text-fg-3">
            {f.time(new Date(alert.created_at))}
          </time>
        </div>
        <p className="mt-1 text-sm text-pretty wrap-break-word text-fg-2">{alert.message}</p>
        <div className="mt-2.5 flex flex-wrap items-center gap-x-2 gap-y-1.5 text-13">
          <AlertKindBadge kind={alert.kind} />
          {open ? (
            <Badge tone={tone} className="bg-transparent ring-1 ring-current/30">
              {t('alerts.open')}
            </Badge>
          ) : alert.resolved_at && alert.kind !== 'recovered' ? (
            <Badge tone="success" icon={CircleCheck}>
              {t('alerts.resolved')} <RelativeTime value={alert.resolved_at} />
            </Badge>
          ) : null}
          {alert.silenced ? (
            <Badge tone="neutral" icon={BellOff}>
              {t('alerts.silenced')}
            </Badge>
          ) : null}
          <span aria-hidden="true" className="mx-0.5 h-3.5 w-px bg-border-strong" />
          {alert.push ? (
            <Link to="/checks" className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <RadioTower className="size-3.5" aria-hidden="true" />
              {t('checks.hostName')}
            </Link>
          ) : alert.github ? (
            <Link to="/github" className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <GitHubMark className="size-3.5" aria-hidden="true" />
              GitHub
            </Link>
          ) : alert.gitlab ? (
            <Link to="/gitlab" className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <GitLabMark className="size-3.5" aria-hidden="true" />
              GitLab
            </Link>
          ) : alert.gitea ? (
            <Link to="/gitea" className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <GiteaMark className="size-3.5" aria-hidden="true" />
              Gitea
            </Link>
          ) : alert.kind === 'slo' && !alert.host_id ? null : (
            <Link to={`/hosts/${alert.host_id}`} className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline" translate="no">
              <Server className="size-3.5" aria-hidden="true" />
              {alert.hostname}
            </Link>
          )}
          {alert.job_id !== null ? (
            <Link
              to={alert.run_id ? `/jobs/${alert.job_id}?run=${alert.run_id}` : `/jobs/${alert.job_id}`}
              className="relative inline-flex min-w-0 items-center gap-1 font-medium text-accent-text hover:underline"
              translate="no"
            >
              <ListChecks className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{alert.job_label ?? `#${alert.job_id}`}</span>
            </Link>
          ) : null}
          {alert.kind === 'slo' && alert.slo_id ? (
            <Link to={`/slos/${alert.slo_id}`} className="relative inline-flex items-center gap-1 font-medium text-accent-text hover:underline">
              <Target className="size-3.5 shrink-0" aria-hidden="true" />
              {t('slo.alertLink')}
            </Link>
          ) : null}
          {alert.incident_id ? (
            <Link to={`/incidents/${alert.incident_id}`} className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <Siren className="size-3.5 shrink-0" aria-hidden="true" />
              {t('alerts.incident', { id: alert.incident_id })}
            </Link>
          ) : null}
          {alert.has_runbook && alert.job_id !== null ? (
            <Link to={`/jobs/${alert.job_id}#runbook`} className="relative inline-flex items-center gap-1 font-medium text-fg-2 hover:text-fg hover:underline">
              <BookOpen className="size-3.5 shrink-0" aria-hidden="true" />
              {t('runbooks.link')}
            </Link>
          ) : null}
        </div>
      </div>
    </li>
  )
}

/** Alerts grouped under the day they were raised, newest first. */
function groupByDay(alerts: Alert[], key: (date: Date) => string) {
  const groups: { day: string; date: Date; items: Alert[] }[] = []
  for (const alert of alerts) {
    const date = new Date(alert.created_at)
    const day = key(date)
    const last = groups.at(-1)
    if (last && last.day === day) last.items.push(alert)
    else groups.push({ day, date, items: [alert] })
  }
  return groups
}

export function AlertsPage() {
  const { t, tn } = useI18n()
  const f = useFormat()
  const now = useNow()
  useDocumentTitle(t('alerts.title'))
  const [params, setParams] = useSearchParams()
  const page = Math.max(1, Number(params.get('page')) || 1)
  const alerts = useAlerts(page)
  const groups = alerts.data ? groupByDay(alerts.data.items, (d) => `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`) : []

  return (
    <>
      <PageHeader
        title={t('alerts.title')}
        lead={t('alerts.lead')}
        actions={
          <ButtonLink to="/notifications" icon={<Send className="size-4" aria-hidden="true" />}>
            {t('alerts.manageChannels')}
          </ButtonLink>
        }
      />
      {alerts.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={6} />
          </LoadingRegion>
        </Card>
      ) : alerts.isError ? (
        <Card>
          <ErrorState error={alerts.error} onRetry={() => alerts.refetch()} />
        </Card>
      ) : alerts.data.items.length === 0 ? (
        <Card>
          <EmptyState
            icon={BellOff}
            title={t('alerts.emptyTitle')}
            body={t('alerts.emptyBody')}
            action={<ButtonLink to="/notifications">{t('alerts.manageChannels')}</ButtonLink>}
          />
        </Card>
      ) : (
        <div className="space-y-6">
          {groups.map((group) => (
            <section key={group.day} aria-labelledby={`day-${group.day}`}>
              <h2 id={`day-${group.day}`} className="mb-2 flex items-baseline gap-2 px-1 text-13 font-semibold text-fg">
                {f.day(group.date, now)}
                <span className="tabular font-normal text-fg-3">{tn('alerts.count', group.items.length)}</span>
              </h2>
              <Card className="relative overflow-hidden">
                <span aria-hidden="true" className="absolute top-6 bottom-6 left-8 w-px bg-border sm:left-9" />
                <ul className="relative divide-y divide-border">
                  {group.items.map((alert) => (
                    <AlertRow key={alert.id} alert={alert} />
                  ))}
                </ul>
              </Card>
            </section>
          ))}
          {alerts.data.total > ALERTS_PER_PAGE ? (
            <Card className="overflow-hidden [&>nav]:border-t-0">
              <Pagination
                page={page}
                perPage={ALERTS_PER_PAGE}
                total={alerts.data.total}
                onPage={(next) => {
                  setParams(next > 1 ? { page: String(next) } : {})
                  window.scrollTo({ top: 0 })
                }}
              />
            </Card>
          ) : null}
        </div>
      )}
    </>
  )
}
