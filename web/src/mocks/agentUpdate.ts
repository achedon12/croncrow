// MSW handlers of the agent self-update endpoints (0.5.0, docs/api.md).
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { AgentUpdateInfo, AgentUpdateState, Host } from '../lib/types'
import type { MockDb } from './db'
import { MOCK_VERSION, olderVersion } from './extras'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** Hosts whose agent has self_update: true in the demo. */
export const SELF_UPDATE_HOSTS = new Set([3, 7])

/** The steps an update goes through, a few seconds each in the demo. */
const STEPS: AgentUpdateState[] = ['pending', 'downloading', 'verifying', 'installing', 'restarting', 'done']
const STEP_MS = 3_000

const REFUSALS: Record<string, string> = {
  cluster: 'agents in cluster mode are updated with their image',
  disabled: 'the agent does not allow it (self_update: true in agent.yml, agent 0.5.0 or later)',
  current: 'the agent is already up to date',
  in_progress: 'an update of this agent is already in progress',
  offline: 'the host is offline',
}

interface Requested {
  version: string
  requested_at: string
  requested_by: string
  started: number
}

export function agentUpdateHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const requests = new Map<number, Requested>()

  const view = (host: Host): AgentUpdateInfo => {
    const req = requests.get(host.id)
    let update: AgentUpdateInfo['update'] = null
    if (req) {
      const step = Math.min(STEPS.length - 1, Math.floor((Date.now() - req.started) / STEP_MS))
      update = { version: req.version, state: STEPS[step] ?? 'done', message: '', requested_at: req.requested_at, requested_by: req.requested_by, changed_at: req.requested_at }
    }
    const self = SELF_UPDATE_HOSTS.has(host.id)
    const agentVersion = update?.state === 'done' ? update.version : host.agent_version
    let reason: AgentUpdateInfo['reason']
    if (host.log_source === 'kubernetes') reason = 'cluster'
    else if (!self) reason = 'disabled'
    else if (!olderVersion(agentVersion, MOCK_VERSION)) reason = 'current'
    else if (update && update.state !== 'done') reason = 'in_progress'
    else if (host.status === 'offline') reason = 'offline'
    return { self_update: self, agent_version: agentVersion, target_version: MOCK_VERSION, can_update: !reason, reason, update }
  }

  const hostOf = (params: Record<string, string | readonly string[] | undefined>) => db.hosts().find((h) => h.id === Number(params.id))

  return [
    http.get(
      '/api/hosts/:id/agent-update',
      authed(({ params }) => {
        const host = hostOf(params)
        return host ? HttpResponse.json(view(host)) : HttpResponse.json({ error: 'host not found' }, { status: 404 })
      }),
    ),
    http.post(
      '/api/hosts/:id/agent-update',
      adminOnly(({ params }) => {
        const host = hostOf(params)
        if (!host) return HttpResponse.json({ error: 'host not found' }, { status: 404 })
        const before = view(host)
        if (!before.can_update) return HttpResponse.json({ error: REFUSALS[before.reason ?? 'current'] }, { status: 409 })
        const now = db.now().toISOString()
        requests.set(host.id, { version: MOCK_VERSION, requested_at: now, requested_by: db.state.users[0]?.email ?? '', started: Date.now() })
        return HttpResponse.json(view(host), { status: 202 })
      }),
    ),
  ]
}
