import type { ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { FileText, ListChecks, Search, SearchX, Server, Tag } from 'lucide-react'
import { ApiError } from '../../lib/api'
import { useSearch } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { SearchResult, SearchScope } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { HostStatusBadge, RunStatusBadge, TypeTag } from '../../components/ui/Badge'
import { Segmented } from '../../components/ui/Form'
import { SearchField } from '../../components/ui/SearchField'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { Snippet } from '../../components/search/Snippet'
import { TagChips } from '../../components/tags/TagChips'

const SCOPES: SearchScope[] = ['all', 'jobs', 'hosts', 'tags', 'output']
/** The longest search the server takes. */
const QUERY_MAX = 200

function Section({ id, title, icon, children }: { id: string; title: string; icon: ReactNode; children: ReactNode }) {
  return (
    <Panel id={id} title={title} icon={icon} bodyClassName="p-0 sm:p-0">
      <ul className="divide-y divide-border">{children}</ul>
    </Panel>
  )
}

const rowClass = 'relative flex items-center gap-3 px-4 py-3 transition-colors duration-150 hover:bg-surface-2/60 sm:px-5'
const linkClass = 'font-medium text-fg after:absolute after:inset-0 hover:underline'

function Results({ data, scope }: { data: SearchResult; scope: SearchScope }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const none = !data.jobs.length && !data.hosts.length && !data.tags.length && !data.runs.length
  if (none) return <Card><EmptyState icon={SearchX} title={t('search.noResults', { query: data.query })} body={scope === 'output' ? t('search.outputHelp') : undefined} /></Card>
  return (
    <div className="space-y-5">
      {data.jobs.length ? (
        <Section id="search-jobs" title={t('palette.jobs')} icon={<ListChecks className="size-4" aria-hidden="true" />}>
          {data.jobs.map((job) => (
            <li key={job.id} className={rowClass}>
              <div className="min-w-0 flex-1">
                <Link to={`/jobs/${job.id}`} className={linkClass} translate="no">
                  {job.label}
                </Link>
                <p className="mt-0.5 truncate text-xs text-fg-3" translate="no">
                  {job.type === 'push' ? t('checks.hostName') : job.hostname}
                </p>
              </div>
              <TypeTag type={job.type} />
            </li>
          ))}
        </Section>
      ) : null}
      {data.hosts.length ? (
        <Section id="search-hosts" title={t('palette.hosts')} icon={<Server className="size-4" aria-hidden="true" />}>
          {data.hosts.map((host) => (
            <li key={host.id} className={rowClass}>
              <div className="min-w-0 flex-1">
                <Link to={`/hosts/${host.id}`} className={linkClass} translate="no">
                  {host.hostname}
                </Link>
                {host.tags.length ? <TagChips tags={host.tags} className="relative mt-1" /> : null}
              </div>
              <HostStatusBadge status={host.status} />
            </li>
          ))}
        </Section>
      ) : null}
      {data.tags.length ? (
        <Section id="search-tags" title={t('tags.title')} icon={<Tag className="size-4" aria-hidden="true" />}>
          {data.tags.map((tag) => (
            <li key={tag.tag} className={rowClass}>
              <Link to={`/jobs?tag=${encodeURIComponent(tag.tag)}`} className={cn(linkClass, 'font-mono text-13')} translate="no">
                {tag.tag}
              </Link>
              <span className="ml-auto text-13 text-fg-3">
                {tn('jobs.count', tag.jobs)} · {tn('hosts.count', tag.hosts)}
              </span>
            </li>
          ))}
        </Section>
      ) : null}
      {data.runs.length ? (
        <Section id="search-output" title={t('search.output')} icon={<FileText className="size-4" aria-hidden="true" />}>
          {data.runs.map((run) => (
            <li key={run.run_id} className="relative px-4 py-3 transition-colors duration-150 hover:bg-surface-2/60 sm:px-5">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Link to={`/jobs/${run.job.id}?run=${run.run_id}`} className={linkClass} translate="no">
                  {run.job.label}
                </Link>
                <span className="text-xs text-fg-3" translate="no">
                  {run.job.type === 'push' ? t('checks.hostName') : run.job.hostname}
                </span>
                <span className="ml-auto flex items-center gap-2">
                  <RunStatusBadge status={run.status} />
                  <RelativeTime value={run.started_at} className="text-13 text-fg-3" />
                </span>
              </div>
              <Snippet text={run.snippet} className="mt-2 rounded-md border border-border bg-surface-2/50 px-2.5 py-1.5" />
              <span className="sr-only">{f.dateTime(run.started_at)}</span>
            </li>
          ))}
        </Section>
      ) : null}
    </div>
  )
}

export function SearchPage() {
  const { t } = useI18n()
  useDocumentTitle(t('search.title'))
  const [params, setParams] = useSearchParams()
  const q = (params.get('q') ?? '').trim().slice(0, QUERY_MAX)
  const rawScope = params.get('scope') as SearchScope | null
  const scope: SearchScope = rawScope && SCOPES.includes(rawScope) ? rawScope : 'all'
  const search = useSearch(q, scope)
  const set = (patch: { q?: string; scope?: SearchScope }) => {
    const next = { q, scope, ...patch }
    const out: Record<string, string> = {}
    if (next.q) out.q = next.q
    if (next.scope !== 'all') out.scope = next.scope
    setParams(out, { replace: true })
  }
  const limited = search.error instanceof ApiError && search.error.status === 429

  return (
    <>
      <PageHeader title={t('search.title')} lead={t('search.lead')} />
      <div className="mb-5 flex flex-col gap-3 md:flex-row md:items-center">
        <SearchField
          value={q}
          onChange={(value) => set({ q: value })}
          label={t('search.label')}
          placeholder={t('search.placeholder')}
          maxLength={QUERY_MAX}
          className="flex-1"
          delay={400}
          focusOnMount={!q}
        />
        <Segmented
          label={t('search.scope')}
          value={scope}
          options={SCOPES.map((value) => ({ value, label: t(`search.scope.${value}`) }))}
          onChange={(value) => set({ scope: value })}
          className="overflow-x-auto"
        />
      </div>
      {scope === 'output' || scope === 'all' ? (
        <p className="-mt-2 mb-4 text-xs text-fg-3">
          {t('search.outputHelp')}{' '}
          <Link to={q ? `/search/output?${new URLSearchParams({ q }).toString()}` : '/search/output'} className="font-medium text-accent hover:underline">
            {t('osearch.fromSearch')}
          </Link>
        </p>
      ) : null}
      {!q ? (
        <Card>
          <EmptyState icon={Search} title={t('search.emptyTitle')} body={t('search.emptyBody')} />
        </Card>
      ) : search.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        </Card>
      ) : limited ? (
        <InlineError>{t('search.tooMany', { seconds: (search.error as ApiError).retryAfter ?? 1 })}</InlineError>
      ) : search.isError ? (
        <Card>
          <ErrorState error={search.error} onRetry={() => search.refetch()} />
        </Card>
      ) : (
        <div className={cn(search.isPlaceholderData && 'opacity-60')}>
          <Results data={search.data} scope={scope} />
        </div>
      )}
    </>
  )
}
