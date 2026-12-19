import type { ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useHistoryView, type HistoryView } from './historyView'
import { ArchiveX, ArrowRight, FilePenLine, History, RotateCcw, Sparkles, type LucideIcon } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { CHANGES_PER_PAGE, useJobChanges } from '../../lib/queries'
import type { JobChange, JobChangeField, JobChangeKind, JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import type { Tone } from '../../components/ui/status'
import { Segmented } from '../../components/ui/Form'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'

/** The order fields are shown in. */
const FIELDS: JobChangeField[] = ['schedule', 'timezone', 'command', 'user', 'unit', 'service', 'source', 'suspended', 'container', 'image']

const KIND: Record<JobChangeKind, { tone: Tone; icon: LucideIcon }> = {
  changed: { tone: 'info', icon: FilePenLine },
  replaced: { tone: 'neutral', icon: ArrowRight },
  appeared: { tone: 'success', icon: Sparkles },
  removed: { tone: 'warning', icon: ArchiveX },
  restored: { tone: 'success', icon: RotateCcw },
}

/** The switch between the runs and the changes, in the history panels' headers. */
export function HistoryViewSwitch() {
  const { t } = useI18n()
  const [view, setView] = useHistoryView()
  return (
    <Segmented<HistoryView>
      size="sm"
      label={t('changes.view')}
      value={view}
      onChange={setView}
      options={[
        { value: 'runs', label: t('changes.viewRuns'), icon: History },
        { value: 'changes', label: t('changes.viewChanges'), icon: FilePenLine },
      ]}
    />
  )
}

function Value({ field, value, kind }: { field: JobChangeField; value: string; kind: 'old' | 'new' }) {
  const { t } = useI18n()
  const shown = field === 'suspended' ? (value ? t('changes.yes') : t('changes.no')) : value
  const Tag = kind === 'old' ? 'del' : 'ins'
  return (
    <Tag
      className={
        kind === 'old'
          ? 'rounded bg-danger-soft px-1.5 py-0.5 font-mono text-13 break-all text-danger line-through decoration-danger/60'
          : 'rounded bg-success-soft px-1.5 py-0.5 font-mono text-13 break-all text-success no-underline'
      }
    >
      <span className="sr-only">{kind === 'old' ? t('changes.before') : t('changes.after')} </span>
      {shown === '' ? <span className="font-sans italic">{t('changes.none')}</span> : shown}
    </Tag>
  )
}

function ChangeEntry({ change, job }: { change: JobChange; job: JobDetail }) {
  const { t } = useI18n()
  const { tone, icon } = KIND[change.kind]
  const fields = FIELDS.filter((f) => change.fields[f])
  let related: ReactNode = null
  if (change.related_job_id) {
    const link = (
      <Link to={`/jobs/${change.related_job_id}`} className="font-medium text-accent-text hover:underline">
        {t('changes.jobNumber', { id: change.related_job_id })}
      </Link>
    )
    related = (
      <p className="text-13 text-fg-3">
        {change.kind === 'replaced' ? t('changes.replacedBy') : t('changes.replaces')} {link}
      </p>
    )
  }
  return (
    <li className="space-y-2 px-4 py-3.5 sm:px-5">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Badge tone={tone} icon={icon}>
          {t(`changes.kind.${change.kind}`)}
        </Badge>
        <RelativeTime value={change.at} className="text-13 text-fg-3" />
        {change.job_id !== job.id ? (
          <Link to={`/jobs/${change.job_id}`} className="text-13 text-fg-3 hover:text-fg hover:underline">
            {t('changes.earlierLine', { id: change.job_id })}
          </Link>
        ) : null}
      </div>
      {fields.length > 0 ? (
        <dl className="grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-[8rem_minmax(0,1fr)]">
          {fields.map((field) => {
            const value = change.fields[field]!
            return (
              <div key={field} className="contents">
                <dt className="text-13 font-medium text-fg-2 sm:pt-0.5">{t(`changes.field.${field}`)}</dt>
                <dd className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <Value field={field} value={value.old} kind="old" />
                  <ArrowRight className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
                  <Value field={field} value={value.new} kind="new" />
                </dd>
              </div>
            )
          })}
        </dl>
      ) : null}
      {related}
    </li>
  )
}

/** The history of a job's definition: what changed, appeared, disappeared, newest first. */
export function ScheduleHistory({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const [params, setParams] = useSearchParams()
  const page = Math.max(1, Number(params.get('changes_page')) || 1)
  const changes = useJobChanges(job.id, page)
  const setPage = (next: number) => {
    const p = new URLSearchParams(params)
    if (next > 1) p.set('changes_page', String(next))
    else p.delete('changes_page')
    setParams(p, { replace: true, preventScrollReset: true })
  }
  return (
    <Panel
      id="history"
      title={t('changes.title')}
      description={t('changes.description')}
      icon={<FilePenLine className="size-4" aria-hidden="true" />}
      actions={<HistoryViewSwitch />}
      bodyClassName="p-0 sm:p-0"
    >
      {changes.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={4} />
        </LoadingRegion>
      ) : changes.isError ? (
        <ErrorState error={changes.error} onRetry={() => changes.refetch()} />
      ) : changes.data.items.length === 0 ? (
        <EmptyState icon={FilePenLine} title={t('changes.empty')} body={t('changes.emptyBody')} />
      ) : (
        <>
          <ol className="divide-y divide-border">
            {changes.data.items.map((change) => (
              <ChangeEntry key={change.id} change={change} job={job} />
            ))}
          </ol>
          <Pagination page={page} perPage={CHANGES_PER_PAGE} total={changes.data.total} onPage={setPage} />
        </>
      )}
    </Panel>
  )
}
