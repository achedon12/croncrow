import { Link, useSearchParams } from 'react-router'
import { FileText, ListTodo, RadioTower, Server, Siren } from 'lucide-react'
import { POSTMORTEMS_PER_PAGE, usePostmortems } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useSessionTeams } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { PostmortemFilters, PostmortemStatusFilter, PostmortemSummary } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { ButtonLink } from '../../components/ui/Button'
import { Checkbox, Segmented, Select } from '../../components/ui/Form'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { PostmortemStatusBadge } from './PostmortemStatusBadge'

const STATUS_FILTERS: PostmortemStatusFilter[] = ['all', 'draft', 'published']

/** The filters of the list, from the address. */
function parsePostmortemFilters(params: URLSearchParams): PostmortemFilters {
  const status = params.get('status') as PostmortemStatusFilter | null
  const team = Number(params.get('team'))
  return {
    status: status && STATUS_FILTERS.includes(status) ? status : 'all',
    team: Number.isInteger(team) && team > 0 ? team : undefined,
    openActions: params.get('open_actions') === 'true',
    page: Math.max(1, Number(params.get('page')) || 1),
  }
}

function toParams(f: PostmortemFilters): URLSearchParams {
  const p = new URLSearchParams()
  if (f.status !== 'all') p.set('status', f.status)
  if (f.team) p.set('team', String(f.team))
  if (f.openActions) p.set('open_actions', 'true')
  if (f.page > 1) p.set('page', String(f.page))
  return p
}

function Row({ item, teamName }: { item: PostmortemSummary; teamName?: string }) {
  const { t, tn } = useI18n()
  const push = item.job_type === 'push'
  return (
    <li className="relative flex gap-3 px-4 py-3.5 transition-colors duration-150 hover:bg-surface-2/60 sm:gap-4 sm:px-5">
      <span className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-full bg-surface-2 text-fg-3">
        <FileText className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
          <Link to={`/postmortems/${item.id}`} className="min-w-0 font-medium text-fg after:absolute after:inset-0 hover:underline" translate="no">
            {item.incident_title}
          </Link>
          <span className="shrink-0 text-13 text-fg-3">
            {t('postmortems.updated')} <RelativeTime value={item.updated_at} />
          </span>
        </div>
        <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1.5 text-13 text-fg-3">
          <PostmortemStatusBadge status={item.status} />
          {item.actions_total ? (
            <span className="inline-flex items-center gap-1 text-fg-2">
              <ListTodo className="size-3.5" aria-hidden="true" />
              {item.actions_open ? tn('postmortems.openActions', item.actions_open) : t('postmortems.allDone')}
            </span>
          ) : null}
          <span aria-hidden="true" className="h-3.5 w-px bg-border-strong" />
          <span className="inline-flex items-center gap-1" translate="no">
            {push ? <RadioTower className="size-3.5" aria-hidden="true" /> : <Server className="size-3.5" aria-hidden="true" />}
            {push ? item.job_label : item.hostname}
          </span>
          {teamName ? <span>· {teamName}</span> : null}
        </div>
      </div>
    </li>
  )
}

/** The post-mortems of the teams the user sees. */
export function PostmortemsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('postmortems.title'))
  const [params, setParams] = useSearchParams()
  const filters = parsePostmortemFilters(params)
  const list = usePostmortems(filters)
  const teams = useSessionTeams()
  const set = (patch: Partial<PostmortemFilters>) => setParams(toParams({ ...filters, page: 1, ...patch }), { replace: true })
  const filtered = filters.status !== 'all' || filters.openActions || Boolean(filters.team)
  const teamName = (id: number) => (teams.length > 1 ? teams.find((x) => x.id === id)?.name : undefined)

  return (
    <>
      <PageHeader
        title={t('postmortems.title')}
        lead={t('postmortems.lead')}
        actions={
          <ButtonLink to="/incidents?status=resolved" icon={<Siren className="size-4" aria-hidden="true" />}>
            {t('postmortems.resolvedIncidents')}
          </ButtonLink>
        }
      />
      <div className="mb-4 flex flex-col gap-3 md:flex-row md:flex-wrap md:items-center">
        <Segmented
          label={t('postmortems.statusFilter')}
          value={filters.status}
          options={STATUS_FILTERS.map((value) => ({ value, label: t(`postmortems.filter.${value}`) }))}
          onChange={(status) => set({ status })}
          className="overflow-x-auto"
        />
        {teams.length > 1 ? (
          <Select
            aria-label={t('postmortems.team')}
            value={filters.team ?? ''}
            onChange={(event) => set({ team: Number(event.target.value) || undefined })}
            wrapperClassName="md:w-52"
          >
            <option value="">{t('postmortems.allTeams')}</option>
            {teams.map((team) => (
              <option key={team.id} value={team.id}>
                {team.name}
              </option>
            ))}
          </Select>
        ) : null}
        <Checkbox label={t('postmortems.withOpenActions')} checked={filters.openActions} onChange={(event) => set({ openActions: event.target.checked })} />
      </div>
      <Card className="overflow-hidden">
        {list.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        ) : list.isError ? (
          <ErrorState error={list.error} onRetry={() => list.refetch()} />
        ) : list.data.items.length === 0 ? (
          <EmptyState
            icon={FileText}
            title={filtered ? t('postmortems.emptyFiltered') : t('postmortems.emptyTitle')}
            body={filtered ? undefined : t('postmortems.emptyBody')}
          />
        ) : (
          <>
            <ul className="divide-y divide-border" aria-label={t('postmortems.title')}>
              {list.data.items.map((item) => (
                <Row key={item.id} item={item} teamName={teamName(item.team_id)} />
              ))}
            </ul>
            <Pagination
              page={filters.page}
              perPage={POSTMORTEMS_PER_PAGE}
              total={list.data.total}
              onPage={(page) => {
                setParams(toParams({ ...filters, page }))
                window.scrollTo({ top: 0 })
              }}
            />
          </>
        )}
      </Card>
    </>
  )
}
