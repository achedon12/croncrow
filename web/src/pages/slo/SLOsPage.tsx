import { useState } from 'react'
import { Link } from 'react-router'
import { Plus, Target } from 'lucide-react'
import { useSLOs } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useCanAny, useSessionTeams } from '../../lib/session'
import { formatSLOPercent, remainingBudget, sloReports } from '../../lib/slo'
import { useI18n } from '../../i18n/useI18n'
import type { SLO } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Select } from '../../components/ui/Form'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { BudgetBar, BurnRates, SLOAlertingBadge, SLOStatusBadge, SLOTargetLabel } from '../../components/slo/SLOParts'
import { SLODialog } from '../../components/slo/SLODialog'

function Row({ slo, teamName }: { slo: SLO; teamName?: string }) {
  const { t, locale } = useI18n()
  const reports = sloReports(slo)
  return (
    <li className="grid gap-3 px-4 py-3.5 sm:px-5 md:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_minmax(0,1fr)] md:items-center" aria-label={slo.name}>
      <div className="min-w-0">
        <Link to={`/slos/${slo.id}`} className="block truncate font-medium text-fg hover:underline">
          {slo.name}
        </Link>
        <div className="mt-0.5 flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-3">
          <SLOTargetLabel slo={slo} teamName={teamName} />
          <span aria-hidden="true">·</span>
          <span>{t('slo.windowDays', { days: slo.window_days })}</span>
        </div>
      </div>
      <ul className="min-w-0 space-y-1 text-13">
        {reports.map(({ kind, report }) => (
          <li key={kind} className="flex min-w-0 flex-wrap items-baseline gap-x-2">
            <span className="text-fg-3">{t(`slo.${kind}`)}</span>
            <span className="tabular font-medium text-fg">{report.sli === null ? t('slo.noRuns') : formatSLOPercent(report.sli, locale, 2)}</span>
            <span className="tabular text-xs text-fg-3">{t('slo.ofObjective', { objective: formatSLOPercent(report.objective, locale) })}</span>
          </li>
        ))}
      </ul>
      <div className="min-w-0 space-y-1.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <SLOStatusBadge status={slo.status} />
          <SLOAlertingBadge slo={slo} />
        </div>
        <BudgetBar remaining={remainingBudget(slo)} status={slo.status} label={t('slo.remaining')} />
        {reports.length ? (
          <BurnRates fast={Math.max(...reports.map((r) => r.report.burn_rate_1h))} slow={Math.max(...reports.map((r) => r.report.burn_rate_24h))} />
        ) : null}
      </div>
    </li>
  )
}

/** Reliability objectives: success rate and punctuality over a window, and their error budgets. */
export function SLOsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('slo.title'))
  const slos = useSLOs()
  const canAdd = useCanAny('editor')
  const teams = useSessionTeams()
  const [team, setTeam] = useState(0)
  const [creating, setCreating] = useState<number | null>(null)
  const all = slos.data ?? []
  const list = team ? all.filter((s) => s.team_id === team) : all
  const teamName = (id: number) => teams.find((x) => x.id === id)?.name
  const troubled = all.filter((s) => s.status !== 'healthy').length
  const add = canAdd ? (
    <Button variant="primary" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setCreating(Date.now())}>
      {t('slo.new')}
    </Button>
  ) : null
  return (
    <>
      <PageHeader
        title={t('slo.title')}
        lead={all.length ? `${tn('slo.count', all.length)}${troubled ? ` · ${tn('slo.troubledCount', troubled)}` : ''}` : t('slo.lead')}
        actions={
          all.length ? (
            <>
              {teams.length > 1 ? (
                <Select aria-label={t('teams.team')} value={team} onChange={(event) => setTeam(Number(event.target.value))} wrapperClassName="w-44">
                  <option value={0}>{t('slo.allTeams')}</option>
                  {teams.map((x) => (
                    <option key={x.id} value={x.id}>
                      {x.name}
                    </option>
                  ))}
                </Select>
              ) : null}
              {add}
            </>
          ) : undefined
        }
      />
      {slos.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        </Card>
      ) : slos.isError ? (
        <Card>
          <ErrorState error={slos.error} onRetry={() => slos.refetch()} />
        </Card>
      ) : all.length === 0 ? (
        <Card>
          <EmptyState icon={Target} title={t('slo.emptyTitle')} body={t('slo.emptyBody')} action={add} />
        </Card>
      ) : (
        <Panel id="slo-list" title={t('slo.title')} icon={<Target className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
          {list.length ? (
            <ul className="divide-y divide-border">
              {list.map((s) => (
                <Row key={s.id} slo={s} teamName={teamName(s.team_id)} />
              ))}
            </ul>
          ) : (
            <p className="px-5 py-6 text-center text-sm text-fg-3">{t('slo.noneInTeam')}</p>
          )}
        </Panel>
      )}
      {creating !== null ? <SLODialog key={creating} onClose={() => setCreating(null)} /> : null}
    </>
  )
}
