// The ticket channels in the demo, like the server (internal/notify/ticket.go,
// docs/tickets.md): GitHub Issues, GitLab Issues and Jira channels, their token
// bound to their URL, and the issues they opened for the incidents.
import type { Channel, ChannelType, Incident, IncidentTicket } from '../lib/types'
import { TICKET_TYPES, ticketBase } from '../lib/channels'
import { URL_CHANGED, sameTarget } from './v09apprise'
import type { MockDb } from './db'

const MASK = '••••'
const GITHUB_REPO = /^[A-Za-z0-9-]{1,39}\/[A-Za-z0-9._-]{1,100}$/
const GITLAB_PROJECT = /^([0-9]{1,20}|[A-Za-z0-9_][A-Za-z0-9_.-]*(\/[A-Za-z0-9_][A-Za-z0-9_.-]*){1,20})$/
const JIRA_PROJECT = /^[A-Za-z][A-Za-z0-9_]{0,49}$/

export function isTicketType(type: string): boolean {
  return TICKET_TYPES.includes(type as ChannelType)
}

/**
 * Why a ticket channel's config is refused, or null. On an update, `previous` is the stored config
 * and `kept` whether the token was sent masked (a kept token only goes to the same URL).
 */
export function ticketError(type: string, config: Record<string, string>, previous?: Record<string, string>, kept = false): string | null {
  if (kept && previous && !sameTarget(config.url, previous.url)) return URL_CHANGED
  if (config.url || type === 'jira') {
    try {
      const url = new URL(config.url ?? '')
      if (url.protocol !== 'https:') return 'url must be an https URL'
      if (url.username || url.search || url.hash) return 'url must be the service’s address, without credentials or a query'
    } catch {
      return 'url must be an https URL'
    }
  }
  if (!config.token) return 'token is required'
  if (type === 'github_issues' && !GITHUB_REPO.test(config.repository ?? '')) return 'repository must be owner/name'
  if (type === 'gitlab_issues' && !GITLAB_PROJECT.test(config.project ?? '')) return 'project must be the project’s path (group/name) or id'
  if (type === 'jira') {
    if (!JIRA_PROJECT.test(config.project ?? '')) return 'project must be a Jira project key, like OPS'
    if (config.deployment === 'server' && config.email) return 'email only applies to Jira Cloud'
    if (config.deployment !== 'server' && !config.email?.includes('@')) return 'email is required on Jira Cloud'
  }
  if ((config.labels ?? '').split(',').filter((l) => l.trim()).length > 10) return 'labels: 10 at most'
  return null
}

/** Restores a ticket channel's masked token on an update; says whether it was kept. */
export function restoreTicketToken(config: Record<string, string>, previous: Channel): boolean {
  if (config.token !== MASK) return false
  config.token = previous.config.token ?? ''
  return Boolean(config.token)
}

/** The issue key a demo channel gives an incident. */
function ticketKey(channel: Channel, number: number): string {
  if (channel.type === 'jira') return `${(channel.config.project ?? 'OPS').toUpperCase()}-${number}`
  return `${channel.type === 'github_issues' ? channel.config.repository : channel.config.project}#${number}`
}

function ticketUrl(channel: Channel, number: number): string {
  const base = ticketBase(channel)
  if (channel.type === 'jira') return `${base}/browse/${ticketKey(channel, number)}`
  if (channel.type === 'github_issues') {
    const site = base === 'https://api.github.com' ? 'https://github.com' : base.replace(/\/api\/v3$/, '')
    return `${site}/${channel.config.repository}/issues/${number}`
  }
  return `${base}/${channel.config.project}/-/issues/${number}`
}

/**
 * The issues the demo's ticket channels opened for an incident: one per enabled channel that takes
 * its kind and its team, as the server would have opened them (the demo reaches no tracker).
 */
export function incidentTickets(db: MockDb, incident: Incident): IncidentTicket[] {
  return db.state.channels
    .filter((c) => isTicketType(c.type) && c.enabled && c.events.includes(incident.kind))
    .filter((c) => c.team_id == null || c.team_id === incident.team_id)
    .map((c) => {
      const number = 100 + incident.id
      const resolved = incident.status === 'resolved'
      const closes = c.config.on_resolve !== 'comment'
      return {
        channel_id: c.id,
        channel_name: c.name,
        service: c.type as IncidentTicket['service'],
        state: resolved && closes ? 'closed' : 'open',
        key: ticketKey(c, number),
        url: ticketUrl(c, number),
        comments: Math.min(Math.max(incident.failures + incident.missed - 1, 0), 20),
        created_at: incident.opened_at,
        closed_at: resolved && closes ? incident.resolved_at : null,
      }
    })
}
