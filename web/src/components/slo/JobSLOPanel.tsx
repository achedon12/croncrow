import { useState } from 'react'
import { Link } from 'react-router'
import { ListChecks, Plus, Tag, Target, Users } from 'lucide-react'
import { useSLOs } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { remainingBudget } from '../../lib/slo'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail, SLO } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { BudgetBar, SLOStatusBadge } from './SLOParts'
import { SLODialog } from './SLODialog'

const TARGET_ICON = { job: ListChecks, tag: Tag, team: Users } as const

function Item({ slo }: { slo: SLO }) {
  const { t } = useI18n()
  const Icon = TARGET_ICON[slo.target]
  return (
    <li className="grid gap-2 py-3 sm:grid-cols-[minmax(0,1fr)_12rem] sm:items-center">
      <div className="min-w-0">
        <Link to={`/slos/${slo.id}`} className="block truncate font-medium text-fg hover:underline">
          {slo.name}
        </Link>
        <span className="mt-0.5 flex min-w-0 items-center gap-1 text-xs text-fg-3">
          <Icon className="size-3.5 shrink-0" aria-hidden="true" />
          <span className="truncate">
            {slo.target === 'tag' ? t('slo.viaTag', { tag: slo.tag }) : slo.target === 'team' ? t('slo.viaTeam') : t('slo.direct')}
            {' · '}
            {t('slo.windowDays', { days: slo.window_days })}
          </span>
          <span className="ml-1">
            <SLOStatusBadge status={slo.status} />
          </span>
        </span>
      </div>
      <BudgetBar remaining={remainingBudget(slo)} status={slo.status} label={t('slo.remaining')} />
    </li>
  )
}

/** The reliability objectives covering a job: its own, its tags' and its team's. Hidden when none, but for editors. */
export function JobSLOPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const slos = useSLOs(job.id)
  const canAdd = useCan(job.team_id, 'editor')
  const [adding, setAdding] = useState<number | null>(null)
  const list = slos.data ?? []
  if (!slos.isSuccess || (!list.length && !canAdd) || job.removed) return null
  return (
    <Panel
      id="slos"
      title={t('slo.jobPanel')}
      icon={<Target className="size-4" aria-hidden="true" />}
      actions={
        canAdd ? (
          <Button size="sm" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setAdding(Date.now())}>
            {t('slo.new')}
          </Button>
        ) : undefined
      }
    >
      {list.length ? (
        <ul className="-my-3 divide-y divide-border">
          {list.map((s) => (
            <Item key={s.id} slo={s} />
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-3">{t('slo.jobPanelEmpty')}</p>
      )}
      {adding !== null ? <SLODialog key={adding} job={job.id} onClose={() => setAdding(null)} /> : null}
    </Panel>
  )
}
