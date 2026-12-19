import { Link, useSearchParams } from 'react-router'
import { FileSearch, ListChecks, SearchX, TriangleAlert, X } from 'lucide-react'
import { ApiError } from '../../lib/api'
import { useHosts, useJob, useJobs, useOutputSearch } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { RUN_STATUSES } from '../../lib/runFilters'
import { OUTPUT_QUERY_MAX, OUTPUT_SEARCH_MODES, OUTPUT_SEARCH_PERIODS, outputSearchToParams, parseOutputSearch, searchable } from '../../lib/outputSearch'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { OutputSearchFilters, OutputSearchPeriod, OutputSearchResult, OutputSearchRun, RunStatus } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Button, ButtonLink } from '../../components/ui/Button'
import { Checkbox, Segmented, Select } from '../../components/ui/Form'
import { RunStatusBadge } from '../../components/ui/Badge'
import { SearchField } from '../../components/ui/SearchField'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { Snippet } from '../../components/search/Snippet'
import { TagFilter } from '../../components/tags/TagFilter'

/** The job filter without a host chosen: the job's name and a way to drop it. */
function JobChip({ id, onClear }: { id: number; onClear: () => void }) {
  const { t } = useI18n()
  const job = useJob(id)
  return (
    <span className="inline-flex h-10 items-center gap-1.5 rounded-lg border border-border bg-surface px-3 text-sm sm:h-9">
      <ListChecks className="size-4 text-fg-3" aria-hidden="true" />
      <span className="max-w-48 truncate" translate="no">
        {job.data?.label ?? `#${id}`}
      </span>
      <button type="button" onClick={onClear} className="-mr-1 rounded p-0.5 text-fg-3 hover:text-fg" aria-label={t('osearch.clearJob')}>
        <X className="size-3.5" aria-hidden="true" />
      </button>
    </span>
  )
}

/** The jobs of the chosen host, to narrow the search to one of them. */
function HostJobSelect({ host, value, onChange }: { host: number; value: number | undefined; onChange: (job: number | undefined) => void }) {
  const { t } = useI18n()
  const jobs = useJobs({ page: 1, host })
  return (
    <Select
      aria-label={t('osearch.job')}
      value={value ?? ''}
      onChange={(event) => onChange(event.target.value ? Number(event.target.value) : undefined)}
      wrapperClassName="lg:w-52"
    >
      <option value="">{t('osearch.allJobs')}</option>
      {jobs.data?.items.map((job) => (
        <option key={job.id} value={job.id}>
          {job.label}
        </option>
      ))}
    </Select>
  )
}

function RunResult({ run }: { run: OutputSearchRun }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const runHref = `/jobs/${run.job.id}?run=${run.run_id}`
  const more = run.match_count - run.lines.length
  return (
    <li className="px-4 py-3 sm:px-5">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <Link to={runHref} className="font-medium text-fg hover:underline" translate="no">
          {run.job.label}
        </Link>
        <span className="text-xs text-fg-3" translate="no">
          {run.job.type === 'push' ? t('checks.hostName') : run.job.hostname}
        </span>
        <span className="text-xs text-fg-3">#{run.run_id}</span>
        <span className="ml-auto flex items-center gap-2">
          <RunStatusBadge status={run.status} />
          <RelativeTime value={run.started_at} className="text-13 text-fg-3" />
        </span>
      </div>
      <span className="sr-only">{f.dateTime(run.started_at)}</span>
      {run.lines.length ? (
        <ol className="mt-2 overflow-hidden rounded-md border border-border bg-surface-2/50" aria-label={tn('osearch.matchingLines', run.match_count)}>
          {run.lines.map((line) => (
            <li key={line.line} className="flex items-baseline border-b border-border last:border-b-0">
              <Link
                to={`${runHref}&line=${line.line}`}
                className="tabular w-16 shrink-0 px-2 py-1.5 text-right font-mono text-xs text-fg-3 hover:text-accent hover:underline"
                aria-label={t('osearch.openLine', { line: line.line })}
              >
                {line.line}
              </Link>
              <Snippet text={line.text} className="min-w-0 flex-1 py-1.5 pr-2.5" />
            </li>
          ))}
        </ol>
      ) : run.snippet ? (
        <Snippet text={run.snippet} className="mt-2 rounded-md border border-border bg-surface-2/50 px-2.5 py-1.5" />
      ) : null}
      {more > 0 ? <p className="mt-1.5 text-xs text-fg-3">{tn('osearch.moreLines', more)}</p> : null}
    </li>
  )
}

function Results({ pages, filters }: { pages: OutputSearchResult[]; filters: OutputSearchFilters }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const runs = pages.flatMap((page) => page.runs)
  const last = pages.at(-1)
  const reason = last?.truncated ? last.reason : undefined
  const scannedRuns = pages.reduce((sum, page) => sum + page.scanned_runs, 0)
  const scannedBytes = pages.reduce((sum, page) => sum + page.scanned_bytes, 0)
  return (
    <div className="space-y-3">
      <p className="tabular text-13 text-fg-3" aria-live="polite">
        {tn('osearch.runs', runs.length)}
        {filters.mode === 'regex' ? ` · ${t('osearch.scanned', { runs: scannedRuns, size: f.bytes(scannedBytes) })}` : ''}
      </p>
      {reason ? (
        <Callout tone="warning" icon={TriangleAlert} role="status">
          <p className="font-medium">{t('osearch.partial')}</p>
          <p className="mt-0.5 text-fg-2">{t(`osearch.partial.${reason}`)}</p>
        </Callout>
      ) : null}
      {runs.length ? (
        <Card className="overflow-hidden">
          <ul className="divide-y divide-border" aria-label={t('osearch.results')}>
            {runs.map((run) => (
              <RunResult key={run.run_id} run={run} />
            ))}
          </ul>
        </Card>
      ) : (
        <Card>
          <EmptyState icon={SearchX} title={t('search.noResults', { query: filters.q })} body={reason ? undefined : t('osearch.noResultsBody')} />
        </Card>
      )}
    </div>
  )
}

/** Why a search failed: too many in a row, a refused pattern, or anything else. */
function SearchError({ error, onRetry }: { error: Error | null; onRetry?: () => void }) {
  const { t } = useI18n()
  if (error instanceof ApiError && error.status === 429) return <InlineError>{t('search.tooMany', { seconds: error.retryAfter ?? 1 })}</InlineError>
  if (error instanceof ApiError && error.status === 400) return <InlineError>{t('osearch.invalid', { reason: error.message })}</InlineError>
  return (
    <Card>
      <ErrorState error={error} onRetry={onRetry} />
    </Card>
  )
}

/** Search what runs printed, by words or a regular expression, with filters. */
export function OutputSearchPage() {
  const { t } = useI18n()
  useDocumentTitle(t('osearch.title'))
  const [params, setParams] = useSearchParams()
  const filters = parseOutputSearch(params)
  const ready = searchable(filters)
  const search = useOutputSearch(filters, ready)
  const hosts = useHosts()
  const change = (patch: Partial<OutputSearchFilters>) => setParams(outputSearchToParams({ ...filters, ...patch }), { replace: true })

  return (
    <>
      <PageHeader
        title={t('osearch.title')}
        lead={t('osearch.lead')}
        actions={
          <ButtonLink to={filters.q ? `/search?${new URLSearchParams({ q: filters.q }).toString()}` : '/search'} variant="ghost" size="sm">
            {t('osearch.everything')}
          </ButtonLink>
        }
      />
      <div role="search" aria-label={t('osearch.title')} className="mb-4 space-y-3">
        <div className="flex flex-col gap-2 lg:flex-row lg:items-center">
          <SearchField
            value={filters.q}
            onChange={(q) => change({ q })}
            label={filters.mode === 'regex' ? t('osearch.pattern') : t('osearch.words')}
            placeholder={filters.mode === 'regex' ? t('osearch.patternPlaceholder') : t('osearch.wordsPlaceholder')}
            maxLength={OUTPUT_QUERY_MAX}
            className="min-w-0 flex-1"
            delay={500}
            focusOnMount={!filters.q}
          />
          <div className="flex flex-wrap items-center gap-2">
            <Segmented
              label={t('osearch.mode')}
              value={filters.mode}
              options={OUTPUT_SEARCH_MODES.map((value) => ({ value, label: t(`osearch.mode.${value}`) }))}
              onChange={(mode) => change({ mode })}
            />
            {filters.mode === 'regex' ? (
              <Checkbox label={t('osearch.ignoreCase')} checked={filters.ignore_case} onChange={(event) => change({ ignore_case: event.target.checked })} />
            ) : null}
          </div>
        </div>
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-4 lg:flex lg:flex-wrap">
          <Select
            aria-label={t('jobs.host')}
            value={filters.host ?? ''}
            onChange={(event) => change({ host: event.target.value ? Number(event.target.value) : undefined, job: undefined })}
            wrapperClassName="lg:w-44"
          >
            <option value="">{t('jobs.allHosts')}</option>
            {hosts.data?.map((host) => (
              <option key={host.id} value={host.id}>
                {host.hostname}
              </option>
            ))}
          </Select>
          {filters.host ? (
            <HostJobSelect host={filters.host} value={filters.job} onChange={(job) => change({ job })} />
          ) : filters.job ? (
            <JobChip id={filters.job} onClear={() => change({ job: undefined })} />
          ) : null}
          <Select
            aria-label={t('runs.status')}
            value={filters.status ?? ''}
            onChange={(event) => change({ status: (event.target.value || undefined) as RunStatus | undefined })}
            wrapperClassName="lg:w-40"
          >
            <option value="">{t('runs.allStatuses')}</option>
            {RUN_STATUSES.map((status) => (
              <option key={status} value={status}>
                {t(`run.${status}`)}
              </option>
            ))}
          </Select>
          <Select
            aria-label={t('osearch.period')}
            value={filters.period}
            onChange={(event) => change({ period: event.target.value as OutputSearchPeriod })}
            wrapperClassName="lg:w-44"
          >
            {OUTPUT_SEARCH_PERIODS.map((period) => (
              <option key={period} value={period}>
                {t(`osearch.period.${period}`)}
              </option>
            ))}
          </Select>
        </div>
        <TagFilter value={filters.tag} onChange={(tag) => change({ tag })} />
        <p className="text-xs text-fg-3">{t(filters.mode === 'regex' ? 'osearch.help.regex' : 'osearch.help.text')}</p>
      </div>

      {!filters.q ? (
        <Card>
          <EmptyState icon={FileSearch} title={t('osearch.emptyTitle')} body={t('osearch.emptyBody')} />
        </Card>
      ) : !ready ? (
        <Card>
          <EmptyState icon={SearchX} title={t('osearch.noWords')} />
        </Card>
      ) : search.data ? (
        <div className={cn('space-y-4', search.isPlaceholderData && 'opacity-60')}>
          <Results pages={search.data.pages} filters={filters} />
          {search.hasNextPage ? (
            <div className="flex justify-center">
              <Button onClick={() => search.fetchNextPage()} loading={search.isFetchingNextPage}>
                {search.data.pages.at(-1)?.truncated ? t('osearch.continue') : t('osearch.more')}
              </Button>
            </div>
          ) : null}
          {search.isFetchNextPageError ? <SearchError error={search.error} /> : null}
        </div>
      ) : search.isError ? (
        <SearchError error={search.error} onRetry={() => search.refetch()} />
      ) : (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        </Card>
      )}
    </>
  )
}
