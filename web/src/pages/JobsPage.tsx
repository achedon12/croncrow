import { useEffect, useId, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { CheckSquare, Copy, ListChecks, Search, SearchX, X } from 'lucide-react'
import { useDuplicates, useHosts, useJobs, useOverview } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { JOB_STATUSES, JOB_TYPES, JOBS_PER_PAGE, activeFilterCount, jobFiltersToParams, parseJobFilters, updateJobFilters } from '../lib/filters'
import { useI18n } from '../i18n/useI18n'
import { useFormat } from '../lib/useFormat'
import { cn } from '../lib/cn'
import type { Job, JobFilters, JobStatus, JobType } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { control, Select } from '../components/ui/Form'
import { Button, ButtonLink } from '../components/ui/Button'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../components/ui/Skeleton'
import { Pagination } from '../components/ui/Pagination'
import { JOB_STATUS, toneText } from '../components/ui/status'
import { JobTable } from '../components/jobs/JobTable'
import { TagFilter } from '../components/tags/TagFilter'
import { BulkBar } from '../components/jobs/BulkActions'
import { atLeast, teamRoleIn, useCanAny, useSession } from '../lib/session'
import { toggleAll, toggleSelection } from '../lib/bulk'
import { ViewsMenu } from '../components/views/ViewsMenu'

function useJobFilters() {
  const [params, setParams] = useSearchParams()
  const filters = parseJobFilters(params)
  const set = (next: JobFilters, replace = false) => setParams(jobFiltersToParams(next), { replace })
  return { filters, set }
}

function SearchBox({ value, onChange }: { value: string; onChange: (q: string) => void }) {
  const { t } = useI18n()
  const id = useId()
  const [text, setText] = useState(value)
  const latest = useRef(onChange)
  useEffect(() => {
    latest.current = onChange
  })
  // Follow the URL when it changes elsewhere (back button, "clear filters").
  const [prev, setPrev] = useState(value)
  if (value !== prev) {
    setPrev(value)
    setText(value)
  }
  useEffect(() => {
    if (text.trim() === value) return
    const timer = window.setTimeout(() => latest.current(text), 300)
    return () => window.clearTimeout(timer)
  }, [text, value])

  return (
    <div className="relative min-w-0 flex-1">
      <label htmlFor={id} className="sr-only">
        {t('jobs.search')}
      </label>
      <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-fg-3" aria-hidden="true" />
      <input
        id={id}
        type="search"
        name="q"
        data-shortcut-search=""
        value={text}
        onChange={(event) => setText(event.target.value)}
        placeholder={t('jobs.searchPlaceholder')}
        autoComplete="off"
        spellCheck={false}
        className={cn(control, 'h-10 pl-9 sm:h-9 pointer-coarse:h-11')}
      />
    </div>
  )
}

/** Status filter as chips, with the fleet-wide count of each status. */
function StatusChips({ value, tag, onChange }: { value: JobStatus | undefined; tag?: string; onChange: (status: JobStatus | undefined) => void }) {
  const { t } = useI18n()
  const f = useFormat()
  const overview = useOverview(true, tag)
  const counts = overview.data?.jobs
  const chip = (active: boolean) =>
    cn(
      'inline-flex h-8 items-center gap-1.5 rounded-full border px-3 text-13 font-medium transition-colors duration-150 pointer-coarse:h-10',
      active ? 'border-fg bg-fg text-canvas' : 'border-border bg-surface text-fg-2 hover:border-border-strong hover:text-fg',
    )
  return (
    <div role="group" aria-label={t('jobs.status')} className="flex flex-wrap gap-1.5">
      <button type="button" aria-pressed={!value} onClick={() => onChange(undefined)} className={chip(!value)}>
        {t('jobs.allStatuses')}
        {counts ? <span className="tabular opacity-70">{f.number(counts.total)}</span> : null}
      </button>
      {JOB_STATUSES.map((status) => {
        const active = value === status
        const { icon: Icon, tone } = JOB_STATUS[status]
        return (
          <button key={status} type="button" aria-pressed={active} onClick={() => onChange(active ? undefined : status)} className={chip(active)}>
            <Icon className={cn('size-3.5', active ? 'text-canvas' : toneText[tone])} aria-hidden="true" />
            {t(`status.${status}`)}
            {counts ? <span className="tabular opacity-70">{f.number(counts[status])}</span> : null}
          </button>
        )
      })}
    </div>
  )
}

/** The duplicates page, with how many groups need a look. */
function DuplicatesLink() {
  const { t, tn } = useI18n()
  const f = useFormat()
  const duplicates = useDuplicates()
  const count = duplicates.data?.items.length ?? 0
  return (
    <ButtonLink to="/jobs/duplicates" icon={<Copy className="size-4" aria-hidden="true" />}>
      {t('duplicates.title')}
      {count ? (
        <>
          <span className="tabular ml-1 rounded-full bg-warning-soft px-1.5 text-xs font-semibold text-warning" aria-hidden="true">
            {f.number(count)}
          </span>
          <span className="sr-only">{tn('duplicates.toReview', count)}</span>
        </>
      ) : null}
    </ButtonLink>
  )
}

export function JobsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('jobs.title'))
  const { filters, set } = useJobFilters()
  const jobs = useJobs(filters)
  const hosts = useHosts()
  const active = activeFilterCount(filters)

  const change = (patch: Partial<Omit<JobFilters, 'page'>>, replace = false) => set(updateJobFilters(filters, patch), replace)

  // Bulk actions: a selection on the page shown, cleared when the list changes.
  const session = useSession().data
  const canBulk = useCanAny('editor')
  const [selecting, setSelecting] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(() => new Set())
  const [anchor, setAnchor] = useState<number | null>(null)
  const listKey = JSON.stringify(filters)
  const [prevKey, setPrevKey] = useState(listKey)
  if (listKey !== prevKey) {
    setPrevKey(listKey)
    setSelected(new Set())
    setAnchor(null)
  }
  const items = jobs.data?.items ?? []
  const canSelect = (job: Job) => atLeast(teamRoleIn(session, job.team_id), 'editor')
  const selectableIds = (id: number) => items.some((job) => job.id === id && canSelect(job))
  const order = items.map((job) => job.id)
  const selection = selecting
    ? {
        selected,
        canSelect,
        onToggle: (id: number, shift: boolean) => {
          setSelected(toggleSelection(selected, order, selectableIds, id, anchor, shift))
          setAnchor(id)
        },
        onToggleAll: () => setSelected(toggleAll(selected, order, selectableIds)),
      }
    : undefined
  const stopSelecting = () => {
    setSelecting(false)
    setSelected(new Set())
    setAnchor(null)
  }

  return (
    <>
      <PageHeader
        title={t('jobs.title')}
        lead={t('jobs.lead')}
        actions={
          <>
            <ViewsMenu kind="jobs" params={jobFiltersToParams({ ...filters, page: 1 })} />
            <DuplicatesLink />
          </>
        }
      />

      <div role="search" aria-label={t('jobs.filters')} className="mb-4 space-y-3">
        <div className="flex flex-col gap-2 sm:flex-row">
          <SearchBox value={filters.q ?? ''} onChange={(q) => change({ q: q.trim() || undefined }, true)} />
          <div className="grid grid-cols-2 gap-2 sm:flex">
            <Select
              aria-label={t('jobs.host')}
              value={filters.host ?? ''}
              onChange={(event) => change({ host: event.target.value ? Number(event.target.value) : undefined })}
              wrapperClassName="sm:w-44"
            >
              <option value="">{t('jobs.allHosts')}</option>
              {hosts.data?.map((host) => (
                <option key={host.id} value={host.id}>
                  {host.hostname}
                </option>
              ))}
            </Select>
            <Select
              aria-label={t('jobs.type')}
              value={filters.type ?? ''}
              onChange={(event) => change({ type: (event.target.value || undefined) as JobType | undefined })}
              wrapperClassName="sm:w-44"
            >
              <option value="">{t('jobs.allTypes')}</option>
              {JOB_TYPES.map((type) => (
                <option key={type} value={type}>
                  {t(`type.${type}`)}
                </option>
              ))}
            </Select>
          </div>
        </div>
        <StatusChips value={filters.status} tag={filters.tag} onChange={(status) => change({ status })} />
        <TagFilter value={filters.tag} onChange={(tag) => change({ tag })} />
      </div>

      <div className="mb-2.5 flex min-h-8 items-center justify-between gap-3">
        <p className="tabular text-13 text-fg-3" aria-live="polite">
          {jobs.data ? tn('jobs.count', jobs.data.total) : ' '}
        </p>
        <div className="flex items-center gap-1">
          {active > 0 ? (
            <Button size="sm" variant="ghost" onClick={() => set({ page: 1 })} icon={<X className="size-4" aria-hidden="true" />}>
              {t('jobs.clear')}
            </Button>
          ) : null}
          {canBulk && items.length > 0 ? (
            <Button
              size="sm"
              variant="ghost"
              aria-pressed={selecting}
              onClick={() => (selecting ? stopSelecting() : setSelecting(true))}
              icon={<CheckSquare className="size-4" aria-hidden="true" />}
            >
              {selecting ? t('bulk.done') : t('bulk.select')}
            </Button>
          ) : null}
        </div>
      </div>

      <Card className={cn('overflow-clip transition-opacity duration-150', jobs.isPlaceholderData && 'opacity-60')}>
        {jobs.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={8} />
          </LoadingRegion>
        ) : jobs.isError ? (
          <ErrorState error={jobs.error} onRetry={() => jobs.refetch()} />
        ) : jobs.data.items.length === 0 ? (
          active > 0 || filters.page > 1 ? (
            <EmptyState
              icon={SearchX}
              title={t('jobs.noMatchTitle')}
              body={t('jobs.noMatchBody')}
              action={<Button onClick={() => set({ page: 1 })}>{t('jobs.clear')}</Button>}
            />
          ) : (
            <EmptyState
              icon={ListChecks}
              title={t('jobs.emptyTitle')}
              body={t('jobs.emptyBody')}
              action={
                <ButtonLink to="/agents?create=1" variant="primary">
                  {t('overview.emptyAction')}
                </ButtonLink>
              }
            />
          )
        ) : (
          <>
            <JobTable jobs={jobs.data.items} selection={selection} />
            <Pagination
              page={filters.page}
              perPage={JOBS_PER_PAGE}
              total={jobs.data.total}
              onPage={(page) => {
                set({ ...filters, page })
                window.scrollTo({ top: 0 })
              }}
            />
          </>
        )}
      </Card>
      {selecting ? (
        <>
          <BulkBar jobs={items.filter((job) => selected.has(job.id))} onClear={() => setSelected(new Set())} onDone={() => setSelected(new Set())} />
          {selected.size > 0 ? <div aria-hidden="true" className="h-40 md:hidden" /> : null}
        </>
      ) : null}
    </>
  )
}
