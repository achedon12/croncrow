import { ExternalLink, Ticket } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { CHANNEL_ICON, isHttpUrl } from '../../lib/channels'
import type { IncidentTicket, TicketState } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import type { Tone } from '../../components/ui/status'

const STATE_TONE: Record<TicketState, Tone> = {
  pending: 'neutral',
  open: 'warning',
  closed: 'success',
  failed: 'danger',
  unknown: 'neutral',
}

/** The issues ticket channels opened for an incident: key, link, state. */
export function IncidentTickets({ tickets }: { tickets: IncidentTicket[] }) {
  const { t } = useI18n()
  return (
    <Panel id="incident-tickets" title={t('tickets.title')} icon={<Ticket className="size-4" aria-hidden="true" />}>
      <ul className="divide-y divide-border">
        {tickets.map((ticket) => {
          const Icon = CHANNEL_ICON[ticket.service]
          const label = ticket.key || t('tickets.noKey')
          return (
            <li key={ticket.channel_id} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-2 first:pt-0 last:pb-0">
              <div className="flex min-w-0 items-center gap-2">
                <Icon className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
                <div className="min-w-0">
                  {ticket.url && isHttpUrl(ticket.url) ? (
                    <a
                      href={ticket.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="inline-flex max-w-full items-center gap-1 font-mono text-13 font-medium text-accent-text hover:underline"
                      translate="no"
                    >
                      <span className="truncate">{label}</span>
                      <ExternalLink className="size-3 shrink-0" aria-hidden="true" />
                    </a>
                  ) : (
                    <span className="font-mono text-13 text-fg-2" translate="no">
                      {label}
                    </span>
                  )}
                  <p className="truncate text-xs text-fg-3">
                    {t(`channels.type.${ticket.service}`)}
                    {ticket.channel_name ? <span translate="no"> · {ticket.channel_name}</span> : null}
                  </p>
                </div>
              </div>
              <Badge tone={STATE_TONE[ticket.state]}>{t(`tickets.state.${ticket.state}`)}</Badge>
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}
