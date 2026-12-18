import { useEffect, useId, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { ListChecks, Search, SearchX, X } from 'lucide-react'
import { useHosts, useJobs } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import {
  JOB_STATUSES,
  JOB_TYPES,
  JOBS_PER_PAGE,
  activeFilterCount,
  jobFiltersToParams,
  parseJobFilters,
  updateJobFilters,
} from '../lib/filters'
import { useI18n } from '../i18n/useI18n'
import type { JobFilters, JobStatus, JobType } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { Input, Select } from '../components/ui/Form'
import { Button } from '../components/ui/Button'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../components/ui/Skeleton'
import { Pagination } from '../components/ui/Pagination'
import { JobList } from '../components/JobList'
import { cn } from '../lib/cn'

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
    <div className="relative">
      <label htmlFor={id} className="sr-only">
        {t('jobs.search')}
      </label>
      <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted" aria-hidden="true" />
      <Input
        id={id}
        type="search"
        name="q"
        value={text}
        onChange={(event) => setText(event.target.value)}
        placeholder={t('jobs.searchPlaceholder')}
        autoComplete="off"
        spellCheck={false}
        className="pl-9"
      />
    </div>
  )
}

export function JobsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('jobs.title'))
  const { filters, set } = useJobFilters()
  const jobs = useJobs(filters)
  const hosts = useHosts()
  const active = activeFilterCount(filters)
  const hostId = useId()
  const typeId = useId()
  const statusId = useId()

  const change = (patch: Partial<Omit<JobFilters, 'page'>>, replace = false) =>
    set(updateJobFilters(filters, patch), replace)

  return (
    <>
      <PageHeader title={t('jobs.title')} lead={t('jobs.lead')} />

      <div role="search" className="mb-4 grid grid-cols-2 gap-2 sm:gap-3 lg:grid-cols-[minmax(0,1fr)_repeat(3,11rem)]">
        <div className="col-span-2 lg:col-span-1">
          <SearchBox value={filters.q ?? ''} onChange={(q) => change({ q: q.trim() || undefined }, true)} />
        </div>
        <div className="col-span-2 sm:col-span-1 lg:col-span-1">
          <label htmlFor={hostId} className="sr-only">
            {t('jobs.host')}
          </label>
          <Select
            id={hostId}
            value={filters.host ?? ''}
            onChange={(event) => change({ host: event.target.value ? Number(event.target.value) : undefined })}
          >
            <option value="">{t('jobs.allHosts')}</option>
            {hosts.data?.map((host) => (
              <option key={host.id} value={host.id}>
                {host.hostname}
              </option>
            ))}
          </Select>
        </div>
        <div className="sm:col-span-1">
          <label htmlFor={typeId} className="sr-only">
            {t('jobs.type')}
          </label>
          <Select
            id={typeId}
            value={filters.type ?? ''}
            onChange={(event) => change({ type: (event.target.value || undefined) as JobType | undefined })}
          >
            <option value="">{t('jobs.allTypes')}</option>
            {JOB_TYPES.map((type) => (
              <option key={type} value={type}>
                {t(`type.${type}`)}
              </option>
            ))}
          </Select>
        </div>
        <div className="sm:col-span-1 lg:col-span-1">
          <label htmlFor={statusId} className="sr-only">
            {t('jobs.status')}
          </label>
          <Select
            id={statusId}
            value={filters.status ?? ''}
            onChange={(event) => change({ status: (event.target.value || undefined) as JobStatus | undefined })}
          >
            <option value="">{t('jobs.allStatuses')}</option>
            {JOB_STATUSES.map((status) => (
              <option key={status} value={status}>
                {t(`status.${status}`)}
              </option>
            ))}
          </Select>
        </div>
      </div>

      <div className="mb-3 flex min-h-9 items-center justify-between gap-3">
        <p className="text-sm text-muted tabular-nums" aria-live="polite">
          {jobs.data ? tn('jobs.count', jobs.data.total) : ' '}
        </p>
        {active > 0 ? (
          <Button size="sm" variant="ghost" onClick={() => set({ page: 1 })} icon={<X className="size-4" aria-hidden="true" />}>
            {t('jobs.clear')}
          </Button>
        ) : null}
      </div>

      <Card className={cn('overflow-hidden transition-opacity duration-150', jobs.isPlaceholderData && 'opacity-60')}>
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
            <EmptyState icon={ListChecks} title={t('jobs.emptyTitle')} body={t('jobs.emptyBody')} />
          )
        ) : (
          <>
            <JobList jobs={jobs.data.items} />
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
    </>
  )
}
