import { useState } from 'react'
import { Link } from 'react-router'
import { ArrowDown, ArrowRight, Link2, Plus } from 'lucide-react'
import { useChains } from '../../lib/queries'
import { useCan, useCanAny } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'
import type { Chain, ChainJob, JobDetail } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { ChainStateBadge } from './ChainStateBadge'
import { ChainDialog } from './ChainDialog'

function Node({ job, current }: { job: ChainJob | JobDetail; current?: boolean }) {
  const body = (
    <>
      <span className="block truncate font-medium text-fg" translate="no">
        {job.label}
      </span>
      <span className="block truncate text-xs text-fg-3" translate="no">
        {job.hostname}
      </span>
    </>
  )
  const box = 'block min-w-0 rounded-lg border px-3 py-2 text-sm'
  return current ? (
    <div className={cn(box, 'border-accent bg-accent-soft')} aria-current="true">
      {body}
    </div>
  ) : (
    <Link to={`/jobs/${job.id}`} className={cn(box, 'border-border bg-surface hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus')}>
      {body}
    </Link>
  )
}

/** The link of a chain between two nodes: its state and window. */
function Edge({ chain }: { chain: Chain }) {
  const f = useFormat()
  return (
    <div className="flex flex-col items-center gap-1 text-center">
      <ChainStateBadge state={chain.state} />
      <span className="text-xs text-fg-3">≤ {f.duration(chain.window_minutes * 60_000)}</span>
    </div>
  )
}

/**
 * The job's chains as a small graph: the jobs it must follow, the job, the
 * jobs that must follow it, each link with its state.
 */
export function ChainPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const chains = useChains(job.id)
  const canAdd = useCanAny('editor')
  const canEditHere = useCan(job.team_id, 'editor')
  const [adding, setAdding] = useState<{ key: number; up?: number; down?: number } | null>(null)
  const list = chains.data ?? []
  const before = list.filter((c) => c.downstream.id === job.id)
  const after = list.filter((c) => c.upstream.id === job.id)
  if (!list.length && !canAdd) return null
  const arrow = (
    <>
      <ArrowRight className="hidden size-4 shrink-0 text-fg-3 sm:block" aria-hidden="true" />
      <ArrowDown className="size-4 shrink-0 text-fg-3 sm:hidden" aria-hidden="true" />
    </>
  )
  return (
    <Panel
      id="chains"
      title={t('chains.panelTitle')}
      description={t('chains.panelLead')}
      icon={<Link2 className="size-4" aria-hidden="true" />}
      actions={
        canAdd ? (
          <div className="flex flex-wrap gap-2">
            {canEditHere ? (
              <Button size="sm" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setAdding({ key: Date.now(), down: job.id })}>
                {t('chains.addBefore')}
              </Button>
            ) : null}
            <Button size="sm" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setAdding({ key: Date.now(), up: job.id })}>
              {t('chains.addAfter')}
            </Button>
          </div>
        ) : undefined
      }
    >
      {list.length === 0 ? (
        <p className="text-sm text-fg-3">{t('chains.none')}</p>
      ) : (
        <div className="flex flex-col items-stretch gap-3 sm:flex-row sm:items-center" data-testid="chain-graph">
          {before.length ? (
            <ul className="flex min-w-0 flex-1 flex-col gap-2" aria-label={t('chains.runsAfter')}>
              {before.map((c) => (
                <li key={c.id} className="flex flex-col items-stretch gap-2 sm:flex-row sm:items-center">
                  <div className="min-w-0 flex-1">
                    <Node job={c.upstream} />
                  </div>
                  <div className="flex items-center justify-center gap-2">
                    {arrow}
                    <Edge chain={c} />
                    {arrow}
                  </div>
                </li>
              ))}
            </ul>
          ) : null}
          <div className="min-w-0 sm:w-56 sm:flex-none">
            <Node job={job} current />
          </div>
          {after.length ? (
            <ul className="flex min-w-0 flex-1 flex-col gap-2" aria-label={t('chains.followedBy')}>
              {after.map((c) => (
                <li key={c.id} className="flex flex-col items-stretch gap-2 sm:flex-row sm:items-center">
                  <div className="flex items-center justify-center gap-2">
                    {arrow}
                    <Edge chain={c} />
                    {arrow}
                  </div>
                  <div className="min-w-0 flex-1">
                    <Node job={c.downstream} />
                  </div>
                </li>
              ))}
            </ul>
          ) : null}
        </div>
      )}
      {list.length ? (
        <p className="mt-3 text-xs text-fg-3">
          <Link to="/chains" className="font-medium text-accent-text hover:underline">
            {t('chains.viewAll')}
          </Link>
        </p>
      ) : null}
      {adding ? <ChainDialog key={adding.key} upstream={adding.up} downstream={adding.down} onClose={() => setAdding(null)} /> : null}
    </Panel>
  )
}
