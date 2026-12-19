import { useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Bell, FileSearch, Pencil, Target, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage, isNotFound } from '../../lib/errors'
import { useSLO, useSLOHistory } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useCan, useSessionTeams } from '../../lib/session'
import { formatBurnRate, formatSLOPercent, sloReports } from '../../lib/slo'
import { useI18n } from '../../i18n/useI18n'
import type { SLO, SLOReport } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Detail, DetailList, Panel } from '../../components/ui/Card'
import { Button, ButtonLink } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'
import { BudgetBar, SLOAlertingBadge, SLOStatusBadge, SLOTargetLabel } from '../../components/slo/SLOParts'
import { BudgetChart } from '../../components/slo/BudgetChart'
import { SLODialog } from '../../components/slo/SLODialog'

function ReportPanel({ kind, report }: { kind: 'success' | 'punctuality'; report: SLOReport }) {
  const { t, locale } = useI18n()
  const f = useFormat()
  return (
    <Panel title={t(`slo.${kind}`)} description={t(`slo.${kind}Explained`)} level={3}>
      <div className="space-y-4">
        <div className="flex flex-wrap items-baseline justify-between gap-2">
          <span className="tabular text-2xl font-semibold text-fg">{report.sli === null ? t('slo.noRuns') : formatSLOPercent(report.sli, locale, 2)}</span>
          <SLOStatusBadge status={report.status} />
        </div>
        <BudgetBar remaining={report.remaining_percent} status={report.status} label={t('slo.remaining')} />
        <DetailList>
          <Detail label={t('slo.objective')}>{formatSLOPercent(report.objective, locale)}</Detail>
          <Detail label={t('slo.goodOfTotal')}>
            <span className="tabular">{t('slo.goodTotal', { good: f.number(report.good), total: f.number(report.total) })}</span>
          </Detail>
          <Detail label={t('slo.allowedFailures')}>
            <span className="tabular">{new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(report.allowed_failures)}</span>
          </Detail>
          <Detail label={t('slo.consumed')}>
            <span className="tabular">{formatSLOPercent(report.consumed_percent, locale, 1)}</span>
          </Detail>
          <Detail label={t('slo.burn1h')}>
            <span className="tabular">{formatBurnRate(report.burn_rate_1h, locale)}</span>
          </Detail>
          <Detail label={t('slo.burn24h')}>
            <span className="tabular">{formatBurnRate(report.burn_rate_24h, locale)}</span>
          </Detail>
        </DetailList>
      </div>
    </Panel>
  )
}

function AlertSettings({ slo }: { slo: SLO }) {
  const { t, locale } = useI18n()
  const parts: string[] = []
  if (slo.alert_budget_percent !== null) parts.push(t('slo.alertBudgetAt', { percent: slo.alert_budget_percent }))
  if (slo.alert_burn_rate !== null) parts.push(t('slo.alertBurnAt', { rate: formatBurnRate(slo.alert_burn_rate, locale) }))
  return <>{parts.length ? parts.join(' · ') : t('slo.noAlerts')}</>
}

/** One reliability objective: its reports and its error budget over the window. */
export function SLODetailPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const slo = useSLO(id)
  const history = useSLOHistory(id)
  const teams = useSessionTeams()
  const teamName = (team: number) => teams.find((x) => x.id === team)?.name
  const navigate = useNavigate()
  const toast = useToast()
  const queryClient = useQueryClient()
  const canEdit = useCan(slo.data?.team_id, 'editor')
  const [editing, setEditing] = useState<number | null>(null)
  const [deleting, setDeleting] = useState(false)
  useDocumentTitle(slo.data?.name ?? t('slo.title'))
  const remove = useMutation({
    mutationFn: () => api.deleteSLO(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['slos'] })
      toast.show(t('slo.deleted'), 'success')
      void navigate('/slos')
    },
  })
  const back = { to: '/slos', label: t('slo.title') }
  if (slo.isPending) {
    return (
      <>
        <PageHeader title={<Skeleton className="h-7 w-56" />} back={back} />
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        </Card>
      </>
    )
  }
  if (slo.isError) {
    return (
      <>
        <PageHeader title={t('slo.title')} back={back} />
        <Card>
          {isNotFound(slo.error) ? (
            <EmptyState icon={FileSearch} title={t('slo.notFound')} action={<ButtonLink to="/slos">{t('slo.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={slo.error} onRetry={() => slo.refetch()} />
          )}
        </Card>
      </>
    )
  }
  const data = slo.data
  const reports = sloReports(data)
  return (
    <>
      <PageHeader
        title={data.name}
        back={back}
        leading={<Target className="size-6 text-fg-3" aria-hidden="true" />}
        lead={data.description || undefined}
        meta={
          <span className="flex flex-wrap items-center gap-2">
            <SLOStatusBadge status={data.status} />
            <SLOAlertingBadge slo={data} />
          </span>
        }
        actions={
          <>
            <ButtonLink to="/alerts" icon={<Bell className="size-4" aria-hidden="true" />}>
              {t('nav.alerts')}
            </ButtonLink>
            {canEdit ? (
              <>
                <Button icon={<Pencil className="size-4" aria-hidden="true" />} onClick={() => setEditing(Date.now())}>
                  {t('slo.edit')}
                </Button>
                <Button
                  variant="danger"
                  icon={<Trash2 className="size-4" aria-hidden="true" />}
                  onClick={() => {
                    remove.reset()
                    setDeleting(true)
                  }}
                >
                  {t('slo.delete')}
                </Button>
              </>
            ) : null}
          </>
        }
      />
      <div className="space-y-5">
        <Card className="p-4 sm:p-5">
          <DetailList className="sm:grid-cols-4">
            <Detail label={t('slo.target')}>
              <SLOTargetLabel slo={data} teamName={teamName(data.team_id)} />
            </Detail>
            <Detail label={t('slo.window')}>{t('slo.windowDays', { days: data.window_days })}</Detail>
            <Detail label={t('slo.jobsCovered')}>{data.jobs}</Detail>
            <Detail label={t('slo.alerts')}>
              <AlertSettings slo={data} />
            </Detail>
            <Detail label={t('slo.createdBy')}>{data.created_by || t('slo.formerAccount')}</Detail>
            <Detail label={t('slo.updated')}>
              <RelativeTime value={data.updated_at} />
            </Detail>
          </DetailList>
        </Card>
        <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
          {reports.map(({ kind, report }) => (
            <ReportPanel key={kind} kind={kind} report={report} />
          ))}
        </div>
        <Panel title={t('slo.historyTitle')} description={t('slo.historyLead')}>
          {history.isPending ? (
            <Skeleton className="h-36 w-full" />
          ) : history.isError ? (
            <ErrorState error={history.error} onRetry={() => history.refetch()} />
          ) : (
            <BudgetChart points={history.data.points} threshold={data.alert_budget_percent} />
          )}
        </Panel>
      </div>
      {editing !== null ? <SLODialog key={editing} slo={data} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting}
        title={t('slo.deleteTitle')}
        body={t('slo.deleteBody', { name: data.name })}
        confirmLabel={t('slo.delete')}
        onConfirm={() => remove.mutate()}
        onClose={() => setDeleting(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
