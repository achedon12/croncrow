import { useI18n } from '../i18n/useI18n'
import { parseTag } from './filters'
import type { Actor, Incident, IncidentFilter, IncidentFilters } from './types'

export const INCIDENT_FILTERS: IncidentFilter[] = ['active', 'open', 'acknowledged', 'resolved', 'all']

/** Reads the filters of the incidents list from the URL; "active" by default. */
export function parseIncidentFilters(params: URLSearchParams): IncidentFilters {
  const status = params.get('status') as IncidentFilter | null
  const q = params.get('q')?.trim()
  const tag = parseTag(params)
  const page = Number(params.get('page'))
  return {
    status: status && INCIDENT_FILTERS.includes(status) ? status : 'active',
    ...(q ? { q } : {}),
    ...(tag ? { tag } : {}),
    page: Number.isInteger(page) && page > 0 ? page : 1,
  }
}

export function incidentFiltersToParams(filters: IncidentFilters): Record<string, string> {
  const out: Record<string, string> = {}
  if (filters.status !== 'active') out.status = filters.status
  if (filters.q) out.q = filters.q
  if (filters.tag) out.tag = filters.tag
  if (filters.page > 1) out.page = String(filters.page)
  return out
}

/** "3 failures, 1 missed run", and who did something, in words. */
export function useIncidentText() {
  const { t, tn } = useI18n()
  return {
    counts: (incident: Pick<Incident, 'failures' | 'missed'>) =>
      [incident.failures ? tn('incident.failures', incident.failures) : null, incident.missed ? tn('incident.missed', incident.missed) : null]
        .filter(Boolean)
        .join(t('health.join')),
    actor: (actor: Actor | null) => (actor ? (actor.kind === 'link' ? t('incident.viaLink', { channel: actor.name }) : actor.name) : t('incident.system')),
  }
}
