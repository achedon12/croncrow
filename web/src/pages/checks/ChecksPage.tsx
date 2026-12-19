import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { Import, Plus, RadioTower } from 'lucide-react'
import { useChecks } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { sortChecks } from '../../lib/checks'
import { useScheduleText } from '../../lib/useScheduleText'
import type { Job } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Badge, JobStatusBadge, MutedTag } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { JOB_STATUS, toneSoft } from '../../components/ui/status'
import { useEditableTeams, useIsAdmin } from '../../lib/session'
import { CheckForm } from './CheckForm'
import { ImportChecksDialog } from './ImportChecksDialog'

function CheckRow({ job }: { job: Job }) {
  const { t } = useI18n()
  const expectation = useScheduleText(job) ?? job.schedule
  const { icon: Icon, tone } = JOB_STATUS[job.status]
  const last = job.last_run?.started_at ?? null
  const next = job.check?.next_expected_at ?? null
  return (
    <li className="relative grid gap-3 px-4 py-3.5 transition-colors duration-150 hover:bg-surface-2/60 sm:px-5 md:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,1fr)_auto] md:items-center md:gap-4">
      <div className="flex min-w-0 items-center gap-3">
        <span className={cn('grid size-8 shrink-0 place-items-center rounded-lg', toneSoft[tone])}>
          <Icon className={cn('size-4', job.status === 'running' && 'motion-safe:animate-spin')} aria-hidden="true" />
        </span>
        <div className="min-w-0">
          <Link to={`/jobs/${job.id}`} className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline" translate="no">
            {job.label}
          </Link>
          <p className="mt-0.5 truncate text-xs text-fg-3">{expectation}</p>
        </div>
      </div>
      <dl className="grid grid-cols-2 gap-3 text-13 md:contents">
        <div className="min-w-0">
          <dt className="text-xs text-fg-3">{t('checks.lastPing')}</dt>
          <dd className="mt-0.5 truncate text-fg-2">{last ? <RelativeTime value={last} /> : t('checks.neverPinged')}</dd>
        </div>
        <div className="min-w-0">
          <dt className="text-xs text-fg-3">{t('checks.nextExpected')}</dt>
          <dd className="mt-0.5 truncate text-fg-2">{next ? <RelativeTime value={next} /> : '—'}</dd>
        </div>
      </dl>
      <div className="flex flex-wrap items-center gap-2 md:justify-end">
        {job.check?.late ? <Badge tone="warning">{t('checks.late')}</Badge> : null}
        {job.muted ? <MutedTag /> : null}
        <JobStatusBadge status={job.status} />
      </div>
    </li>
  )
}

export function ChecksPage() {
  const { t } = useI18n()
  useDocumentTitle(t('checks.title'))
  const checks = useChecks()
  const navigate = useNavigate()
  const [creating, setCreating] = useState(0)
  const [importing, setImporting] = useState(0)
  const isAdmin = useIsAdmin()
  // Importing takes the right to add checks to a team.
  const teams = useEditableTeams()
  const canImport = teams ? teams.length > 0 : isAdmin
  const button = !isAdmin ? undefined : (
    <Button variant="primary" onClick={() => setCreating(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('checks.new')}
    </Button>
  )
  const importButton = !canImport ? null : (
    <Button onClick={() => setImporting(Date.now())} icon={<Import className="size-4" aria-hidden="true" />}>
      {t('import.open')}
    </Button>
  )
  const list = checks.data ? sortChecks(checks.data) : []
  const actions =
    importButton || (list.length && button) ? (
      <>
        {importButton}
        {list.length ? button : null}
      </>
    ) : undefined
  return (
    <>
      <PageHeader title={t('checks.title')} lead={t('checks.lead')} actions={actions} />
      <Panel id="checks" title={t('checks.title')} icon={<RadioTower className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
        {checks.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        ) : checks.isError ? (
          <ErrorState error={checks.error} onRetry={() => checks.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState icon={RadioTower} title={t('checks.emptyTitle')} body={t('checks.emptyBody')} action={button} />
        ) : (
          <ul className="divide-y divide-border">
            {list.map((job) => (
              <CheckRow key={job.id} job={job} />
            ))}
          </ul>
        )}
      </Panel>
      {importing ? <ImportChecksDialog key={importing} open teams={teams} onClose={() => setImporting(0)} /> : null}
      {creating ? <CheckForm key={creating} open onClose={() => setCreating(0)} onSaved={(job) => navigate(`/jobs/${job.id}`)} /> : null}
    </>
  )
}
