import { Link, useSearchParams } from 'react-router'
import { FileText, RadioTower, Server, Siren } from 'lucide-react'
import { INCIDENTS_PER_PAGE, useIncidents } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { INCIDENT_FILTERS, incidentFiltersToParams, parseIncidentFilters, useIncidentText } from '../../lib/incidents'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Incident, IncidentFilters } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { ButtonLink } from '../../components/ui/Button'
import { Segmented } from '../../components/ui/Form'
import { SearchField } from '../../components/ui/SearchField'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { TagFilter } from '../../components/tags/TagFilter'
import { IncidentStatusBadge } from '../../components/incidents/IncidentBadge'
import { INCIDENT_STATUS, toneSoft } from '../../components/ui/status'

function IncidentRow({ incident }: { incident: Incident }) {
  const { t } = useI18n()
  const text = useIncidentText()
  const { icon: Icon, tone } = INCIDENT_STATUS[incident.status]
  return (
    <li className="relative flex gap-3 px-4 py-3.5 transition-colors duration-150 hover:bg-surface-2/60 sm:gap-4 sm:px-5">
      <span className={cn('mt-0.5 grid size-8 shrink-0 place-items-center rounded-full', toneSoft[tone])}>
        <Icon className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1">
          <Link to={`/incidents/${incident.id}`} className="min-w-0 font-medium text-fg after:absolute after:inset-0 hover:underline" translate="no">
            {incident.title}
          </Link>
          <span className="shrink-0 text-13 text-fg-3">
            {t('incident.opened')} <RelativeTime value={incident.opened_at} />
          </span>
        </div>
        <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1.5 text-13 text-fg-3">
          <IncidentStatusBadge status={incident.status} />
          <span className="text-fg-2">{text.counts(incident)}</span>
          <span aria-hidden="true" className="h-3.5 w-px bg-border-strong" />
          <span className="inline-flex items-center gap-1" translate="no">
            {incident.push ? <RadioTower className="size-3.5" aria-hidden="true" /> : <Server className="size-3.5" aria-hidden="true" />}
            {incident.push ? t('checks.hostName') : incident.hostname}
          </span>
          {incident.status === 'acknowledged' && incident.acknowledged_by ? (
            <span>
              {t('incident.ackedBy', { name: text.actor(incident.acknowledged_by) })}
            </span>
          ) : null}
          {incident.status === 'resolved' && incident.resolved_at ? (
            <span>
              {t('incident.resolvedAt')} <RelativeTime value={incident.resolved_at} />
            </span>
          ) : null}
        </div>
      </div>
    </li>
  )
}

export function IncidentsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('incidents.title'))
  const [params, setParams] = useSearchParams()
  const filters = parseIncidentFilters(params)
  const incidents = useIncidents(filters)
  const set = (patch: Partial<IncidentFilters>) => setParams(incidentFiltersToParams({ ...filters, page: 1, ...patch }), { replace: true })
  const filtered = Boolean(filters.q || filters.tag) || filters.status !== 'active'

  return (
    <>
      <PageHeader
        title={t('incidents.title')}
        lead={t('incidents.lead')}
        actions={
          <ButtonLink to="/postmortems" icon={<FileText className="size-4" aria-hidden="true" />}>
            {t('postmortems.title')}
          </ButtonLink>
        }
      />
      <div className="mb-4 space-y-3">
        <div className="flex flex-col gap-3 md:flex-row md:items-center">
          <Segmented
            label={t('incidents.statusFilter')}
            value={filters.status}
            options={INCIDENT_FILTERS.map((value) => ({ value, label: t(`incidents.filter.${value}`) }))}
            onChange={(status) => set({ status })}
            className="overflow-x-auto"
          />
          <SearchField
            value={filters.q ?? ''}
            onChange={(q) => set({ q: q || undefined })}
            label={t('incidents.search')}
            placeholder={t('incidents.searchPlaceholder')}
            className="flex-1"
          />
        </div>
        <TagFilter value={filters.tag} onChange={(tag) => set({ tag })} />
      </div>
      <Card className="overflow-hidden">
        {incidents.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={5} />
          </LoadingRegion>
        ) : incidents.isError ? (
          <ErrorState error={incidents.error} onRetry={() => incidents.refetch()} />
        ) : incidents.data.items.length === 0 ? (
          <EmptyState
            icon={Siren}
            tone={filtered ? 'neutral' : 'success'}
            title={filtered ? t('incidents.emptyFiltered') : t('incidents.emptyTitle')}
            body={filtered ? undefined : t('incidents.emptyBody')}
          />
        ) : (
          <>
            <ul className="divide-y divide-border" aria-label={t('incidents.title')}>
              {incidents.data.items.map((incident) => (
                <IncidentRow key={incident.id} incident={incident} />
              ))}
            </ul>
            <Pagination
              page={filters.page}
              perPage={INCIDENTS_PER_PAGE}
              total={incidents.data.total}
              onPage={(page) => {
                setParams(incidentFiltersToParams({ ...filters, page }))
                window.scrollTo({ top: 0 })
              }}
            />
          </>
        )}
      </Card>
    </>
  )
}
