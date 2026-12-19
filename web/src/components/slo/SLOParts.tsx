import { Link } from 'react-router'
import { CircleAlert, CircleCheck, Flame, ListChecks, Tag, TriangleAlert, Users } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { formatBurnRate, formatSLOPercent, statusTone } from '../../lib/slo'
import type { SLO, SLOStatus } from '../../lib/types'
import { Badge } from '../ui/Badge'

const STATUS_ICON = { healthy: CircleCheck, at_risk: TriangleAlert, exhausted: CircleAlert } as const

/** An objective's status: healthy, at risk or exhausted. */
export function SLOStatusBadge({ status }: { status: SLOStatus }) {
  const { t } = useI18n()
  return (
    <Badge tone={statusTone(status)} icon={STATUS_ICON[status]}>
      {t(`slo.status.${status}`)}
    </Badge>
  )
}

/** An alert of the objective is raised. */
export function SLOAlertingBadge({ slo }: { slo: Pick<SLO, 'budget_alerting' | 'burn_alerting'> }) {
  const { t } = useI18n()
  if (!slo.budget_alerting && !slo.burn_alerting) return null
  return (
    <Badge tone="danger" icon={Flame}>
      {t('slo.alerting')}
    </Badge>
  )
}

/** The remaining error budget as a bar, coloured by status. */
export function BudgetBar({ remaining, status, label, className }: { remaining: number; status: SLOStatus; label: string; className?: string }) {
  const { locale } = useI18n()
  const tone = statusTone(status)
  return (
    <div className={cn('min-w-0', className)}>
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="truncate text-fg-3">{label}</span>
        <span className={cn('tabular shrink-0 font-medium', tone === 'danger' ? 'text-danger' : tone === 'warning' ? 'text-warning' : 'text-fg')}>
          {formatSLOPercent(remaining, locale, 1)}
        </span>
      </div>
      <div className="mt-1 h-1.5 overflow-hidden rounded-full bg-surface-3" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(remaining)}>
        <div
          className={cn('h-full rounded-full', tone === 'danger' ? 'bg-danger' : tone === 'warning' ? 'bg-warning' : 'bg-success')}
          style={{ width: `${Math.min(100, Math.max(0, remaining))}%` }}
        />
      </div>
    </div>
  )
}

/** What an objective covers: a job (linked), a tag or a team. */
export function SLOTargetLabel({ slo, teamName }: { slo: SLO; teamName?: string }) {
  const { t } = useI18n()
  if (slo.target === 'job') {
    return slo.job ? (
      <Link to={`/jobs/${slo.job.id}`} className="inline-flex min-w-0 items-center gap-1 text-accent-text hover:underline" translate="no">
        <ListChecks className="size-3.5 shrink-0" aria-hidden="true" />
        <span className="truncate">
          {slo.job.label} · {slo.job.hostname}
        </span>
      </Link>
    ) : (
      <span className="text-fg-3">{t('slo.jobGone')}</span>
    )
  }
  if (slo.target === 'tag') {
    return (
      <span className="inline-flex min-w-0 items-center gap-1">
        <Tag className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
        <span className="truncate font-mono" translate="no">
          {slo.tag}
        </span>
      </span>
    )
  }
  return (
    <span className="inline-flex min-w-0 items-center gap-1">
      <Users className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
      <span className="truncate">{t('slo.teamTarget', { team: teamName ?? `#${slo.team_id}` })}</span>
    </span>
  )
}

/** Burn rates of the last hour and the last 24 hours. */
export function BurnRates({ fast, slow }: { fast: number; slow: number }) {
  const { t, locale } = useI18n()
  return (
    <span className="tabular text-xs text-fg-3">
      {t('slo.burnShort', { fast: formatBurnRate(fast, locale), slow: formatBurnRate(slow, locale) })}
    </span>
  )
}
