import { Link, useSearchParams } from 'react-router'
import { History, SearchX, X } from 'lucide-react'
import { useHosts, useRunList, RUN_LIST_PER_PAGE } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { JOB_TYPES } from '../../lib/filters'
import { RUN_ANOMALIES, RUN_RANGES, RUN_STATUSES, DEFAULT_RUN_RANGE, activeRunFilterCount, parseRunFilters, runFiltersToParams, updateRunFilters } from '../../lib/runFilters'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { JobType, RunAnomalyFilter, RunFilters, RunRange, RunStatus } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Select } from '../../components/ui/Form'
import { Button } from '../../components/ui/Button'
import { RunStatusBadge, TypeTag } from '../../components/ui/Badge'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { SearchField } from '../../components/ui/SearchField'
import { TagFilter } from '../../components/tags/TagFilter'
import { DurationAnomalyBadge } from '../../components/runs/DurationAnomalyBadge'
import { FreezeBadge } from '../../components/runs/FreezeBadge'
import { ViewsMenu } from '../../components/views/ViewsMenu'

/** Every run of the jobs the caller sees, across hosts, with filters that saved views keep. */
export function RunsPage() {
  const { t, tn } = useI18n()
  const f = useFormat()
  useDocumentTitle(t('runs.title'))
  const [params, setParams] = useSearchParams()
  const filters = parseRunFilters(params)
  const runs = useRunList(filters)
  const hosts = useHosts()
  const active = activeRunFilterCount(filters)
  const set = (next: RunFilters, replace = false) => setParams(runFiltersToParams(next), { replace })
  const change = (patch: Partial<Omit<RunFilters, 'page'>>, replace = false) => set(updateRunFilters(filters, patch), replace)

  return (
    <>
      <PageHeader title={t('runs.title')} lead={t('runs.lead')} actions={<ViewsMenu kind="runs" params={params} />} />

      <div role="search" aria-label={t('runs.filters')} className="mb-4 space-y-3">
        <div className="flex flex-col gap-2 lg:flex-row">
          <SearchField
            value={filters.q ?? ''}
            onChange={(q) => change({ q: q.trim() || undefined }, true)}
            label={t('runs.search')}
            placeholder={t('runs.searchPlaceholder')}
            maxLength={200}
            className="min-w-0 flex-1"
          />
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:flex">
            <Select
              aria-label={t('jobs.host')}
              value={filters.host ?? ''}
              onChange={(event) => change({ host: event.target.value ? Number(event.target.value) : undefined })}
              wrapperClassName="lg:w-40"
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
              wrapperClassName="lg:w-36"
            >
              <option value="">{t('jobs.allTypes')}</option>
              {JOB_TYPES.map((type) => (
                <option key={type} value={type}>
                  {t(`type.${type}`)}
                </option>
              ))}
            </Select>
            <Select
              aria-label={t('runs.status')}
              value={filters.status ?? ''}
              onChange={(event) => change({ status: (event.target.value || undefined) as RunStatus | undefined })}
              wrapperClassName="lg:w-36"
            >
              <option value="">{t('runs.allStatuses')}</option>
              {RUN_STATUSES.map((status) => (
                <option key={status} value={status}>
                  {t(`run.${status}`)}
                </option>
              ))}
            </Select>
            <Select
              aria-label={t('runs.anomaly')}
              value={filters.anomaly ?? ''}
              onChange={(event) => change({ anomaly: (event.target.value || undefined) as RunAnomalyFilter | undefined })}
              wrapperClassName="lg:w-40"
            >
              <option value="">{t('runs.anomalyAll')}</option>
              {RUN_ANOMALIES.map((anomaly) => (
                <option key={anomaly} value={anomaly}>
                  {t(`runs.anomaly.${anomaly}`)}
                </option>
              ))}
            </Select>
            <Select
              aria-label={t('runs.range')}
              value={filters.range ?? DEFAULT_RUN_RANGE}
              onChange={(event) => change({ range: event.target.value as RunRange })}
              wrapperClassName="lg:w-36"
            >
              {RUN_RANGES.map((range) => (
                <option key={range} value={range}>
                  {t(`runs.range.${range}`)}
                </option>
              ))}
            </Select>
          </div>
        </div>
        <TagFilter value={filters.tag} onChange={(tag) => change({ tag })} />
      </div>

      <div className="mb-2.5 flex min-h-8 items-center justify-between gap-3">
        <p className="tabular text-13 text-fg-3" aria-live="polite">
          {runs.data ? tn('runs.count', runs.data.total) : ' '}
        </p>
        {active > 0 ? (
          <Button size="sm" variant="ghost" onClick={() => set({ page: 1 })} icon={<X className="size-4" aria-hidden="true" />}>
            {t('jobs.clear')}
          </Button>
        ) : null}
      </div>

      <Card className={cn('overflow-clip transition-opacity duration-150', runs.isPlaceholderData && 'opacity-60')}>
        {runs.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={8} />
          </LoadingRegion>
        ) : runs.isError ? (
          <ErrorState error={runs.error} onRetry={() => runs.refetch()} />
        ) : runs.data.items.length === 0 ? (
          active > 0 || filters.page > 1 ? (
            <EmptyState icon={SearchX} title={t('runs.noMatchTitle')} body={t('runs.noMatchBody')} action={<Button onClick={() => set({ page: 1 })}>{t('jobs.clear')}</Button>} />
          ) : (
            <EmptyState icon={History} title={t('runs.emptyTitle')} body={t('runs.emptyBody')} />
          )
        ) : (
          <>
            <ul className="divide-y divide-border">
              {runs.data.items.map((run) => (
                <li key={run.id} className="relative flex items-center gap-3 px-4 py-3 transition-colors duration-150 hover:bg-surface-2/60 sm:px-5">
                  <div className="min-w-0 flex-1">
                    <Link
                      to={`/jobs/${run.job.id}?run=${run.id}`}
                      data-shortcut-item=""
                      className="block truncate text-sm font-medium text-fg after:absolute after:inset-0 hover:underline"
                      translate="no"
                    >
                      {run.job.label}
                    </Link>
                    <p className="mt-0.5 flex min-w-0 items-center gap-2 text-xs text-fg-3">
                      <span className="truncate" translate="no">
                        {run.job.hostname}
                      </span>
                      <TypeTag type={run.job.type} className="hidden sm:inline-flex" />
                    </p>
                  </div>
                  <div className="relative hidden gap-1 sm:flex">
                    <DurationAnomalyBadge run={run} />
                    <FreezeBadge run={run} />
                  </div>
                  <span className="tabular hidden w-20 shrink-0 text-right text-13 text-fg-2 md:block">
                    {run.duration_ms !== null ? f.duration(run.duration_ms) : '–'}
                  </span>
                  <div className="flex w-28 shrink-0 flex-col items-end gap-1">
                    <RunStatusBadge status={run.status} />
                    <RelativeTime value={run.scheduled_at ?? run.started_at} className="text-xs text-fg-3" />
                  </div>
                </li>
              ))}
            </ul>
            <Pagination
              page={filters.page}
              perPage={RUN_LIST_PER_PAGE}
              total={runs.data.total}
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
