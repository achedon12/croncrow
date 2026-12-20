// Export to Loki and syslog in the demo (1.0.0, docs/export.md), like the
// server (internal/api/export.go): server admins only, https and public
// addresses only (the demo has no CRONCROW_EXPORT_ALLOW_PRIVATE), a
// password or token never returned and kept only for the URL it was given
// with. Nothing leaves the browser: the test button answers like a
// collector that took the event.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { ExportDestination, ExportDestinationInput, ExportKind, RunStatus } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const DESTINATIONS_MAX = 20
const NAME_MAX = 100
const SECRET_MAX = 1024
const CA_MAX = 64 << 10
const TEAMS_MAX = 100
const KINDS: ExportKind[] = ['run', 'incident', 'audit']
const STATUSES: RunStatus[] = ['success', 'failed', 'missed', 'unknown']
const TAG = /^[a-z0-9][a-z0-9_-]{0,31}$/
const HOST = /^(?=.{1,253}$)[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?)*\.?$/i
const TENANT = /^[A-Za-z0-9!._*'()|-]{1,150}$/
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/
const PRIVATE_NEEDED =
  'this address is not allowed: private and local addresses need CRONCROW_EXPORT_ALLOW_PRIVATE=true, and link-local and cloud metadata addresses are never reached'

/** A destination as the demo keeps it: the URL its secret was given for, never the secret. */
export interface MockExportDestination extends Omit<ExportDestination, 'secret_set' | 'status' | 'queued'> {
  secret_for: string | null
}

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

/** Whether a host is an IP address or name the server would refuse without the variable. */
function blockedHost(host: string): boolean {
  const h = host.replace(/^\[|\]$/g, '').toLowerCase()
  if (h === 'localhost' || h === 'localhost.') return true
  const v4 = h.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/)
  if (v4) {
    const [a, b] = [Number(v4[1]), Number(v4[2])]
    return a === 10 || a === 127 || a === 0 || (a === 169 && b === 254) || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) || (a === 100 && b >= 64 && b <= 127) || a >= 224
  }
  return h.includes(':') && (h === '::1' || h.startsWith('fc') || h.startsWith('fd') || h.startsWith('fe80') || h === '::')
}

/** The target a secret is bound to: scheme, host, port and path. */
function target(raw: string): string {
  try {
    const u = new URL(raw)
    const port = u.port || (u.protocol === 'https:' ? '443' : '80')
    return `${u.protocol}//${u.hostname.toLowerCase()}:${port}${u.pathname.replace(/\/+$/, '')}`
  } catch {
    return ''
  }
}

function seed(db: MockDb): MockExportDestination[] {
  const ago = (minutes: number) => new Date(db.now().getTime() - minutes * 60_000).toISOString()
  const base = {
    enabled: true,
    url: '',
    tenant: '',
    auth: '' as const,
    username: '',
    address: '',
    transport: '' as const,
    ca_pem: '',
    server_name: '',
    facility: 16,
    kinds: [] as ExportKind[],
    statuses: [] as RunStatus[],
    tags: [] as string[],
    team_filter: false,
    teams: [] as number[],
    include_output: false,
    sent: 0,
    dropped: 0,
    last_success_at: null,
    last_error_at: null,
    last_error: '',
    secret_for: null,
  }
  return [
    {
      ...base,
      id: 1,
      name: 'Grafana Cloud',
      type: 'loki',
      url: 'https://logs-prod-012.grafana.net',
      tenant: '',
      auth: 'basic',
      username: '734120',
      secret_for: target('https://logs-prod-012.grafana.net'),
      include_output: true,
      sent: 18_442,
      last_success_at: ago(0.4),
      created_at: ago(60 * 24 * 12),
      updated_at: ago(60 * 24 * 3),
    },
    {
      ...base,
      id: 2,
      name: 'SIEM (syslog)',
      type: 'syslog',
      address: 'siem.example.com:6514',
      transport: 'tls',
      facility: 13,
      kinds: ['incident', 'audit'],
      sent: 1_207,
      dropped: 12,
      last_success_at: ago(95),
      last_error_at: ago(2),
      last_error: 'dial tcp 203.0.113.40:6514: i/o timeout',
      created_at: ago(60 * 24 * 30),
      updated_at: ago(60 * 24 * 30),
    },
  ]
}

/** The demo's export destinations, seeded on first use. */
export function exportState(db: MockDb): MockExportDestination[] {
  return (db.state.exportDestinations ??= seed(db))
}

function view(d: MockExportDestination): ExportDestination {
  const { secret_for, ...rest } = d
  const failing = d.last_error_at !== null && (d.last_success_at === null || d.last_error_at > d.last_success_at)
  return {
    ...rest,
    secret_set: secret_for !== null,
    status: failing ? 'error' : d.last_success_at ? 'ok' : 'new',
    queued: failing ? 37 : 0,
  }
}

/** Applies and checks a body like the server; returns an error message, or null. */
function apply(db: MockDb, b: ExportDestinationInput, d: MockExportDestination): string | null {
  const oldTarget = target(d.url)
  const oldAuth = d.auth
  const str = (v: unknown) => (typeof v === 'string' ? v : '')
  if (b.name !== undefined) d.name = str(b.name).trim()
  if (b.enabled !== undefined) d.enabled = Boolean(b.enabled)
  if (b.url !== undefined) d.url = str(b.url).trim().replace(/\/+$/, '')
  if (b.tenant !== undefined) d.tenant = str(b.tenant).trim()
  if (b.auth !== undefined) d.auth = str(b.auth).trim().toLowerCase().replace('none', '') as ExportDestination['auth']
  if (b.username !== undefined) d.username = str(b.username).trim()
  if (b.address !== undefined) d.address = str(b.address).trim()
  if (b.transport !== undefined) d.transport = str(b.transport).trim().toLowerCase() as ExportDestination['transport']
  if (b.ca_pem !== undefined) d.ca_pem = str(b.ca_pem)
  if (b.server_name !== undefined) d.server_name = str(b.server_name).trim()
  if (b.facility !== undefined) d.facility = Number(b.facility)
  if (b.kinds !== undefined) d.kinds = [...new Set(b.kinds)].sort()
  if (b.statuses !== undefined) d.statuses = [...new Set(b.statuses)].sort()
  if (b.tags !== undefined) d.tags = [...new Set((b.tags ?? []).map((t) => String(t).trim().toLowerCase()).filter(Boolean))].sort()
  if (b.team_filter !== undefined) d.team_filter = Boolean(b.team_filter)
  if (b.teams !== undefined) d.teams = [...new Set(b.teams)].sort((x, y) => x - y)
  if (b.include_output !== undefined) d.include_output = Boolean(b.include_output)

  if (!d.name || [...d.name].length > NAME_MAX || CONTROL.test(d.name)) return `name: 1 to ${NAME_MAX} characters`
  if (d.type === 'loki') {
    let u: URL
    try {
      u = new URL(d.url)
    } catch {
      return 'url: an https URL without credentials, query or fragment, such as https://loki.example.com'
    }
    if (u.username || u.password || u.search || u.hash) return 'url: an https URL without credentials, query or fragment, such as https://loki.example.com'
    if (u.protocol === 'http:') return 'url: https only; http needs CRONCROW_EXPORT_ALLOW_PRIVATE=true (a Loki on a private network)'
    if (u.protocol !== 'https:') return 'url: an https URL, such as https://loki.example.com'
    if (blockedHost(u.hostname)) return `url: ${PRIVATE_NEEDED}`
    if (d.tenant && !TENANT.test(d.tenant)) return "tenant: Loki's tenant (X-Scope-OrgID), 150 letters, digits or !._*'()|- at most"
    if (!['', 'basic', 'bearer'].includes(d.auth)) return 'auth: none, basic or bearer'
    if (d.auth === 'basic' && (!d.username || d.username.length > 200 || d.username.includes(':'))) return 'username: 1 to 200 characters, without a colon'
    if (d.auth !== 'basic') d.username = ''
    d.address = ''
    d.transport = ''
    d.ca_pem = ''
    d.server_name = ''
  } else {
    const m = d.address.match(/^(\[[^\]]+\]|[^:]+):(\d+)$/)
    if (!m) return "address: the collector's host:port, such as syslog.example.com:6514"
    const port = Number(m[2])
    if (port < 1 || port > 65535) return 'address: the port is a number from 1 to 65535'
    if (blockedHost(m[1]!)) return PRIVATE_NEEDED
    if (!m[1]!.startsWith('[') && !HOST.test(m[1]!)) return 'the host is not a valid name or IP address'
    if (!['tcp', 'tls', 'udp'].includes(d.transport)) return 'transport: tcp, tls or udp'
    if (!Number.isInteger(d.facility) || d.facility < 0 || d.facility > 23) return 'facility: 0 to 23 (16 is local0)'
    if (d.transport !== 'tls') {
      d.ca_pem = ''
      d.server_name = ''
    }
    if (d.server_name && !HOST.test(d.server_name)) return "server_name: the host name the collector's certificate holds"
    if (d.ca_pem.length > CA_MAX) return 'ca_pem: 64 KB at most'
    if (d.ca_pem.trim() && !d.ca_pem.includes('-----BEGIN CERTIFICATE-----')) return 'ca_pem: no certificate found in the PEM'
    d.url = ''
    d.tenant = ''
    d.auth = ''
    d.username = ''
  }
  if (d.kinds.some((k) => !KINDS.includes(k))) return 'kinds: run, incident or audit'
  if (d.statuses.some((s) => !STATUSES.includes(s))) return 'statuses: success, failed, missed or unknown'
  const bad = d.tags.find((t) => !TAG.test(t))
  if (bad) return `tags: "${bad}" is not a tag: use 1 to 32 lowercase letters, digits, - or _, starting with a letter or a digit`
  if (d.tags.length > 10) return 'tags: at most 10 tags'
  if (!d.team_filter) d.teams = []
  if (d.teams.length > TEAMS_MAX) return `teams: ${TEAMS_MAX} at most`
  if (d.team_filter && d.teams.length === 0) return 'teams: choose at least one team, or turn the team filter off'
  if (d.teams.some((id) => !db.state.teams.some((t) => t.id === id))) return 'teams: a team does not exist'

  if (d.type !== 'loki' || d.auth === '') {
    if (b.secret) return 'secret: only for a Loki with basic or bearer authentication'
    d.secret_for = null
    return null
  }
  if (b.secret === undefined) {
    if (d.secret_for === null) return 'secret: the password (basic) or token (bearer) is required'
    if (oldTarget !== target(d.url)) return 'secret: changing the URL needs the password or token again'
    if (oldAuth !== d.auth) return 'secret: changing the authentication needs the password or token again'
    return null
  }
  if (!b.secret || b.secret.length > SECRET_MAX) return `secret: 1 to ${SECRET_MAX} characters`
  if (CONTROL.test(b.secret)) return 'secret: no control characters'
  d.secret_for = target(d.url)
  return null
}

export function exportHandlers(db: MockDb, adminOnly: Wrap) {
  const find = (id: string | readonly string[] | undefined) => exportState(db).find((d) => d.id === Number(id))
  const taken = (name: string, id: number) => exportState(db).some((d) => d.id !== id && d.name.toLowerCase() === name.toLowerCase())
  const sorted = () => [...exportState(db)].sort((a, b) => a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) || a.id - b.id)

  return [
    http.get(
      '/api/export/destinations',
      adminOnly(() => {
        const items = sorted().map(view)
        return HttpResponse.json({ items, total: items.length })
      }),
    ),
    http.post(
      '/api/export/destinations',
      adminOnly(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as ExportDestinationInput | null
        if (!body) return error(400, 'request body is empty')
        const type = String(body.type ?? '').trim().toLowerCase()
        if (type !== 'loki' && type !== 'syslog') return error(400, 'type: loki or syslog')
        const list = exportState(db)
        const now = db.now().toISOString()
        const d: MockExportDestination = {
          id: Math.max(0, ...list.map((x) => x.id)) + 1,
          name: '',
          type,
          enabled: true,
          url: '',
          tenant: '',
          auth: '',
          username: '',
          address: '',
          transport: type === 'syslog' ? 'tcp' : '',
          ca_pem: '',
          server_name: '',
          facility: 16,
          kinds: [],
          statuses: [],
          tags: [],
          team_filter: false,
          teams: [],
          include_output: false,
          sent: 0,
          dropped: 0,
          last_success_at: null,
          last_error_at: null,
          last_error: '',
          created_at: now,
          updated_at: now,
          secret_for: null,
        }
        const problem = apply(db, body, d)
        if (problem) return error(400, problem)
        if (taken(d.name, d.id)) return error(409, 'another export destination has this name')
        if (list.length >= DESTINATIONS_MAX) return error(409, 'too many export destinations')
        list.push(d)
        db.record('export_destination.create', 'export_destination', d.id, d.name, `${d.type} ${d.type === 'loki' ? d.url : `${d.transport}://${d.address}`}`)
        db.save()
        return HttpResponse.json(view(d), { status: 201 })
      }),
    ),
    http.get(
      '/api/export/destinations/:id',
      adminOnly(({ params }) => {
        const d = find(params.id)
        return d ? HttpResponse.json(view(d)) : error(404, 'export destination not found')
      }),
    ),
    http.patch(
      '/api/export/destinations/:id',
      adminOnly(async ({ params, request }) => {
        const d = find(params.id)
        if (!d) return error(404, 'export destination not found')
        const body = (await request.json().catch(() => null)) as ExportDestinationInput | null
        if (!body) return error(400, 'request body is empty')
        if (body.type !== undefined && body.type !== d.type) return error(400, "type: a destination's type cannot change; make another one")
        const next: MockExportDestination = structuredClone(d)
        const problem = apply(db, body, next)
        if (problem) return error(400, problem)
        if (taken(next.name, d.id)) return error(409, 'another export destination has this name')
        next.updated_at = db.now().toISOString()
        Object.assign(d, next)
        db.record('export_destination.update', 'export_destination', d.id, d.name, body.secret ? `${d.auth}: replaced` : '')
        db.save()
        return HttpResponse.json(view(d))
      }),
    ),
    http.delete(
      '/api/export/destinations/:id',
      adminOnly(({ params }) => {
        const d = find(params.id)
        if (!d) return error(404, 'export destination not found')
        db.state.exportDestinations = exportState(db).filter((x) => x !== d)
        db.record('export_destination.delete', 'export_destination', d.id, d.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/export/destinations/:id/test',
      adminOnly(({ params }) => {
        const d = find(params.id)
        if (!d) return error(404, 'export destination not found')
        db.record('export_destination.test', 'export_destination', d.id, d.name, 'test event sent')
        db.save()
        return HttpResponse.json({ ok: true })
      }),
    ),
  ]
}
