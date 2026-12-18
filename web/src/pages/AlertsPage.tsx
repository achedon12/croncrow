import { Link, useSearchParams } from 'react-router'
import { BellOff, ListChecks, Send, Server } from 'lucide-react'
import { ALERTS_PER_PAGE, useAlerts } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { Alert } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { Badge } from '../components/ui/Badge'
import { ALERT_KIND, toneText } from '../components/ui/status'
import { ButtonLink } from '../components/ui/Button'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../components/ui/Skeleton'
import { Pagination } from '../components/ui/Pagination'
import { RelativeTime } from '../components/ui/RelativeTime'
import { CircleCheck } from 'lucide-react'

function AlertRow({ alert }: { alert: Alert }) {
  const { t } = useI18n()
  const { icon: Icon, tone } = ALERT_KIND[alert.kind]
  return (
    <li className="flex gap-3 px-4 py-4 sm:gap-4 sm:px-5">
      <span className={cn('mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg bg-subtle', toneText[tone])}>
        <Icon className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
          <p className="min-w-0 font-medium text-fg">
            {alert.title || t(`alerts.kind.${alert.kind}`)}
            {alert.title ? <span className="ml-2 text-sm font-normal text-muted">{t(`alerts.kind.${alert.kind}`)}</span> : null}
          </p>
          <RelativeTime value={alert.created_at} className="text-sm text-muted" />
        </div>
        <p className="mt-1 text-sm text-pretty break-words text-fg/90">{alert.message}</p>
        <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm">
          <Link
            to={`/hosts/${alert.host_id}`}
            className="inline-flex items-center gap-1 font-medium text-link hover:underline"
            translate="no"
          >
            <Server className="size-3.5" aria-hidden="true" />
            {alert.hostname}
          </Link>
          {alert.job_id !== null ? (
            <Link to={alert.run_id ? `/jobs/${alert.job_id}?run=${alert.run_id}` : `/jobs/${alert.job_id}`} className="inline-flex min-w-0 items-center gap-1 font-medium text-link hover:underline" translate="no">
              <ListChecks className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{alert.job_label ?? `#${alert.job_id}`}</span>
            </Link>
          ) : null}
          {alert.kind !== 'recovered' ? (
            alert.resolved_at ? (
              <Badge tone="ok" icon={CircleCheck}>
                {t('alerts.resolved')} <RelativeTime value={alert.resolved_at} />
              </Badge>
            ) : (
              <Badge tone={tone} icon={Icon}>
                {t('alerts.open')}
              </Badge>
            )
          ) : null}
        </div>
      </div>
    </li>
  )
}

export function AlertsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('alerts.title'))
  const [params, setParams] = useSearchParams()
  const page = Math.max(1, Number(params.get('page')) || 1)
  const alerts = useAlerts(page)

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
      <Card className="overflow-hidden">
        {alerts.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={6} />
          </LoadingRegion>
        ) : alerts.isError ? (
          <ErrorState error={alerts.error} onRetry={() => alerts.refetch()} />
        ) : alerts.data.items.length === 0 ? (
          <EmptyState icon={BellOff} title={t('alerts.emptyTitle')} body={t('alerts.emptyBody')} />
        ) : (
          <>
            <ul className="divide-y divide-line">
              {alerts.data.items.map((alert) => (
                <AlertRow key={alert.id} alert={alert} />
              ))}
            </ul>
            <Pagination
              page={page}
              perPage={ALERTS_PER_PAGE}
              total={alerts.data.total}
              onPage={(next) => {
                setParams(next > 1 ? { page: String(next) } : {})
                window.scrollTo({ top: 0 })
              }}
            />
          </>
        )}
      </Card>
    </>
  )
}
