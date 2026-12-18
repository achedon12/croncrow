import { Link } from 'react-router'
import { ChevronRight, CircleCheck, Siren } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Overview } from '../../lib/types'

/** The open and acknowledged incidents, one line linking to the list. */
export function IncidentsSummary({ data }: { data: Overview }) {
  const { t, tn } = useI18n()
  if (!data.incidents) return null
  const { open, acknowledged } = data.incidents
  const calm = open + acknowledged === 0
  const parts = [open ? tn('overview.incidentsOpen', open) : null, acknowledged ? tn('overview.incidentsAcknowledged', acknowledged) : null].filter(Boolean)
  return (
    <section aria-labelledby="incidents-summary-title">
      <h2 id="incidents-summary-title" className="sr-only">
        {t('incidents.title')}
      </h2>
      <Link
        to="/incidents"
        className={cn(
          'group flex items-center gap-3 rounded-xl border px-4 py-3 shadow-xs transition-colors duration-150 sm:px-5',
          calm ? 'border-border bg-surface hover:bg-surface-2/60' : open ? 'border-danger/30 bg-danger-soft hover:border-danger/50' : 'border-warning/30 bg-warning-soft hover:border-warning/50',
        )}
      >
        {calm ? <CircleCheck className="size-4 shrink-0 text-success" aria-hidden="true" /> : <Siren className={cn('size-4 shrink-0', open ? 'text-danger' : 'text-warning')} aria-hidden="true" />}
        <span className="min-w-0 flex-1 text-sm font-medium text-fg">{calm ? t('overview.noIncidents') : parts.join(t('health.join'))}</span>
        <span className="shrink-0 text-13 font-medium text-fg-2 group-hover:text-fg">{t('overview.viewIncidents')}</span>
        <ChevronRight className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
      </Link>
    </section>
  )
}
