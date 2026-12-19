import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRight, Link2, List, Network, Pencil, Plus, Trash2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { useChains } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { atLeast, teamRoleIn, useCanAny, useSession } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { Chain, ChainJob, ChainRun } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'
import { ChainStateBadge } from '../../components/chains/ChainStateBadge'
import { ChainDialog } from '../../components/chains/ChainDialog'
import { ChainGraphView } from '../../components/chains/ChainGraphView'
import { Segmented } from '../../components/ui/Form'

function End({ job, run, label }: { job: ChainJob; run: ChainRun | null; label: string }) {
  const { t } = useI18n()
  return (
    <div className="min-w-0 flex-1">
      <span className="block text-xs text-fg-3">{label}</span>
      <Link to={`/jobs/${job.id}`} className="block truncate font-medium text-fg hover:underline" translate="no">
        {job.label}
      </Link>
      <span className="block truncate text-xs text-fg-3">
        <span translate="no">{job.hostname}</span>
        {run ? (
          <>
            {' · '}
            {t(`run.${run.status}`)} <RelativeTime value={run.ended_at ?? run.started_at} />
          </>
        ) : null}
      </span>
    </div>
  )
}

/** Chains: which jobs must run after which. */
export function ChainsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('chains.title'))
  const chains = useChains()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const session = useSession().data
  const canAdd = useCanAny('editor')
  const canEdit = (c: Chain) => session?.role === 'admin' || atLeast(teamRoleIn(session, c.team_id), 'editor')
  const [params, setParams] = useSearchParams()
  const view = params.get('view') === 'graph' ? 'graph' : 'list'
  const setView = (v: 'list' | 'graph') =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (v === 'graph') next.set('view', 'graph')
        else next.delete('view')
        return next
      },
      { replace: true },
    )
  const [editing, setEditing] = useState<{ chain?: Chain; key: number } | null>(null)
  const [deleting, setDeleting] = useState<Chain | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteChain(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['chains'] })
      setDeleting(null)
      toast.show(t('chains.deleted'), 'success')
    },
  })
  const list = chains.data ?? []
  const broken = list.filter((c) => c.state === 'missed' || c.state === 'after_failure').length
  const add = canAdd ? (
    <Button variant="primary" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setEditing({ key: Date.now() })}>
      {t('chains.new')}
    </Button>
  ) : null
  return (
    <>
      <PageHeader
        title={t('chains.title')}
        lead={list.length ? `${tn('chains.count', list.length)}${broken ? ` · ${tn('chains.brokenCount', broken)}` : ''}` : t('chains.lead')}
        actions={
          list.length ? (
            <>
              <Segmented
                label={t('chains.viewLabel')}
                value={view}
                onChange={setView}
                options={[
                  { value: 'list', label: t('chains.viewList'), icon: List },
                  { value: 'graph', label: t('chains.viewGraph'), icon: Network },
                ]}
              />
              {add}
            </>
          ) : undefined
        }
      />
      {view === 'graph' && list.length ? (
        <ChainGraphView />
      ) : chains.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        </Card>
      ) : chains.isError ? (
        <Card>
          <ErrorState error={chains.error} onRetry={() => chains.refetch()} />
        </Card>
      ) : list.length === 0 ? (
        <Card>
          <EmptyState icon={Link2} title={t('chains.emptyTitle')} body={t('chains.emptyBody')} action={add} />
        </Card>
      ) : (
        <Panel id="chain-list" title={t('chains.title')} icon={<Link2 className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
          <ul className="divide-y divide-border">
            {list.map((c) => (
              <li key={c.id} className="flex flex-col gap-3 px-4 py-3.5 sm:px-5 md:flex-row md:items-center" aria-label={`${c.upstream.label} → ${c.downstream.label}`}>
                <div className="flex min-w-0 flex-1 items-center gap-3">
                  <End job={c.upstream} run={c.upstream_run} label={t('chains.upstream')} />
                  <ArrowRight className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
                  <End job={c.downstream} run={c.downstream_run} label={t('chains.downstream')} />
                </div>
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                  <ChainStateBadge state={c.state} />
                  <span className="text-xs text-fg-3">{t('chains.within', { duration: f.minutes(c.window_minutes) })}</span>
                  {canEdit(c) ? (
                    <div className="flex items-center" role="group" aria-label={t('chains.actions', { name: `${c.upstream.label} → ${c.downstream.label}` })}>
                      <IconButton label={t('chains.edit')} size="sm" onClick={() => setEditing({ chain: c, key: Date.now() })}>
                        <Pencil className="size-4" aria-hidden="true" />
                      </IconButton>
                      <IconButton
                        label={t('chains.delete')}
                        size="sm"
                        onClick={() => {
                          remove.reset()
                          setDeleting(c)
                        }}
                      >
                        <Trash2 className="size-4" aria-hidden="true" />
                      </IconButton>
                    </div>
                  ) : null}
                </div>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      {editing ? <ChainDialog key={editing.key} chain={editing.chain} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('chains.deleteTitle')}
        body={deleting ? t('chains.deleteBody', { upstream: deleting.upstream.label, downstream: deleting.downstream.label }) : ''}
        confirmLabel={t('chains.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
