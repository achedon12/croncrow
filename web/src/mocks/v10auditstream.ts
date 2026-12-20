// Audit log stream and export in the demo (1.0.0, docs/audit-log.md), like
// the server (internal/api/auditstream.go): server admins only, an https
// and public URL (the demo has no CRONCROW_EXPORT_ALLOW_PRIVATE), a
// signing secret generated (shown once) or given, never returned again and
// kept only for the URL it was given with. Nothing leaves the browser: the
// test button answers like a receiver that took the entry. The export
// filters the demo's audit log like the server, CSV cells that a
// spreadsheet would read as a formula kept as text.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { AuditEntry, AuditWebhook, AuditWebhookInput } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const URL_MAX = 2000
const SECRET_MIN = 16
const SECRET_MAX = 1024
const EXPORT_MAX_DAYS = 366
const EXPORT_MAX_ROWS = 100_000
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/
const PRIVATE_NEEDED =
  'url: this address is not allowed: private and local addresses need CRONCROW_EXPORT_ALLOW_PRIVATE=true, and link-local and cloud metadata addresses are never reached'

/** The stream as the demo keeps it: the URL its secret was given for, never the secret. */
export interface MockAuditWebhook {
  enabled: boolean
  url: string
  secret_for: string | null
  last_delivered_id: number | null
  last_delivered_at: string | null
  last_error: string
  last_error_at: string | null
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

/** The target a secret is bound to: scheme, host, port, path and query. */
function target(raw: string): string {
  try {
    const u = new URL(raw)
    const port = u.port || (u.protocol === 'https:' ? '443' : '80')
    return `${u.protocol}//${u.hostname.toLowerCase()}:${port}${u.pathname.replace(/\/+$/, '')}?${u.search}`
  } catch {
    return ''
  }
}

function checkURL(raw: string): string | null {
  if (!raw || raw.length > URL_MAX) return `url: the webhook's URL, such as https://siem.example.com/hooks/croncrow, ${URL_MAX} characters at most`
  let u: URL
  try {
    u = new URL(raw)
  } catch {
    return 'url: an https URL without credentials or fragment, such as https://siem.example.com/hooks/croncrow'
  }
  if (u.username || u.password || u.hash) return 'url: an https URL without credentials or fragment, such as https://siem.example.com/hooks/croncrow'
  if (u.protocol === 'http:') return 'url: https only; http needs CRONCROW_EXPORT_ALLOW_PRIVATE=true (a receiver on a private network)'
  if (u.protocol !== 'https:') return 'url: an https URL, such as https://siem.example.com/hooks/croncrow'
  if (blockedHost(u.hostname)) return PRIVATE_NEEDED
  return null
}

function seed(db: MockDb): MockAuditWebhook {
  const url = 'https://siem.example.com/hooks/croncrow'
  return {
    enabled: true,
    url,
    secret_for: target(url),
    last_delivered_id: db.state.audit[0]?.id ?? null,
    last_delivered_at: new Date(db.now().getTime() - 40_000).toISOString(),
    last_error: '',
    last_error_at: null,
  }
}

/** The demo's audit log stream, seeded on first use. */
export function auditStreamState(db: MockDb): MockAuditWebhook {
  return (db.state.auditWebhook ??= seed(db))
}

function view(db: MockDb, w: MockAuditWebhook): AuditWebhook {
  const { secret_for, ...rest } = w
  const failing = w.last_error_at !== null && (w.last_delivered_at === null || w.last_error_at >= w.last_delivered_at)
  // The demo's receiver takes every entry: what was recorded since is delivered as it is shown.
  if (w.enabled && w.url && !failing) {
    const top = db.state.audit[0]?.id ?? null
    if (top !== null && top !== w.last_delivered_id) {
      w.last_delivered_id = top
      w.last_delivered_at = db.now().toISOString()
    }
  }
  return {
    ...rest,
    secret_set: secret_for !== null,
    status: !w.enabled ? 'off' : failing ? 'error' : w.last_delivered_at ? 'ok' : 'new',
    pending: 0,
  }
}

/** A cell a spreadsheet would read as a formula, kept as text. */
export function csvCell(v: string): string {
  return v && '=+-@\t\r'.includes(v[0]!) ? `'${v}` : v
}

function csvField(v: string): string {
  return /[",\r\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v
}

function auditCsv(entries: AuditEntry[]): string {
  const head = ['id', 'at', 'actor', 'user_id', 'api_token', 'action', 'target_type', 'target_id', 'target', 'details', 'ip']
  const rows = entries.map((e) =>
    [
      String(e.id),
      e.at.replace(/\.\d{3}Z$/, 'Z'),
      csvCell(e.actor),
      e.user_id === null ? '' : String(e.user_id),
      csvCell(e.api_token ?? ''),
      csvCell(e.action),
      csvCell(e.target_type),
      e.target_id === null ? '' : String(e.target_id),
      csvCell(e.target),
      csvCell(e.details),
      csvCell(e.ip),
    ]
      .map(csvField)
      .join(','),
  )
  return [head.join(','), ...rows].join('\r\n') + '\r\n'
}

const ymd = (d: Date) => d.toISOString().slice(0, 10).replace(/-/g, '')

export function auditStreamHandlers(db: MockDb, adminOnly: Wrap) {
  return [
    http.get(
      '/api/audit/webhook',
      adminOnly(() => {
        const w = auditStreamState(db)
        return HttpResponse.json(view(db, w))
      }),
    ),
    http.put(
      '/api/audit/webhook',
      adminOnly(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as AuditWebhookInput | null
        if (!body) return error(400, 'request body is empty')
        const w = auditStreamState(db)
        const next = { ...w }
        if (body.enabled !== undefined) next.enabled = Boolean(body.enabled)
        if (body.url !== undefined) next.url = String(body.url).trim()
        const problem = checkURL(next.url)
        if (problem) return error(400, problem)
        let secret = ''
        let how = ''
        if (body.generate_secret && body.secret !== undefined) return error(400, 'secret: give one or generate one, not both')
        if (body.generate_secret) {
          const bytes = new Uint8Array(32)
          crypto.getRandomValues(bytes)
          secret = 'whsec_' + Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
          how = 'generated'
        } else if (body.secret !== undefined) {
          const s = String(body.secret)
          if (s.length < SECRET_MIN || s.length > SECRET_MAX) return error(400, `secret: ${SECRET_MIN} to ${SECRET_MAX} characters`)
          if (CONTROL.test(s)) return error(400, 'secret: no control characters')
          how = 'given'
        } else if (w.secret_for === null) {
          return error(400, 'secret: generate a signing secret or give one')
        } else if (target(w.url) !== target(next.url)) {
          return error(400, 'secret: changing the URL needs the signing secret again (give it or generate a new one)')
        }
        if (how) next.secret_for = target(next.url)
        Object.assign(w, next)
        const host = new URL(w.url).host
        db.record('audit_webhook.update', 'audit_webhook', null, 'audit log stream', `https://${host}, enabled ${w.enabled}${how ? `\nsigning secret ${how}` : ''}`)
        db.save()
        return HttpResponse.json({ ...view(db, w), ...(how === 'generated' ? { secret } : {}) })
      }),
    ),
    http.delete(
      '/api/audit/webhook',
      adminOnly(() => {
        db.state.auditWebhook = { enabled: false, url: '', secret_for: null, last_delivered_id: null, last_delivered_at: null, last_error: '', last_error_at: null }
        db.record('audit_webhook.delete', 'audit_webhook', null, 'audit log stream')
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/audit/webhook/test',
      adminOnly(() => {
        const w = auditStreamState(db)
        if (!w.url) return error(404, 'no audit log stream is set')
        db.record('audit_webhook.test', 'audit_webhook', null, 'audit log stream', 'test entry delivered')
        db.save()
        return HttpResponse.json({ ok: true })
      }),
    ),
    http.get(
      '/api/audit/export',
      adminOnly(({ request }) => {
        const url = new URL(request.url)
        const format = url.searchParams.get('format')
        if (format !== 'csv' && format !== 'json') return error(400, 'format must be csv or json')
        const rawFrom = url.searchParams.get('from')
        const rawTo = url.searchParams.get('to')
        if (!rawFrom || !rawTo) return error(400, 'from and to are required (RFC 3339 times)')
        const from = new Date(rawFrom)
        const to = new Date(rawTo)
        if (Number.isNaN(from.getTime())) return error(400, 'from must be an RFC 3339 time')
        if (Number.isNaN(to.getTime())) return error(400, 'to must be an RFC 3339 time')
        if (to <= from) return error(400, 'to must be after from')
        if (to.getTime() - from.getTime() > EXPORT_MAX_DAYS * 86_400_000) return error(400, `the period is ${EXPORT_MAX_DAYS} days at most`)
        const q = url.searchParams.get('q')?.trim().toLowerCase() ?? ''
        const action = url.searchParams.get('action')?.trim() ?? ''
        if (q.length > 200 || action.length > 64) return error(400, 'search too long')
        const all = db.state.audit
          .filter((e) => e.at >= from.toISOString() && e.at < to.toISOString())
          .filter((e) => !q || [e.actor, e.action, e.target, e.details, e.ip, e.api_token ?? ''].some((f) => f.toLowerCase().includes(q)))
          .filter((e) => !action || (action.endsWith('.') ? e.action.startsWith(action) : e.action === action))
          .sort((a, b) => a.id - b.id)
        const entries = all.slice(0, EXPORT_MAX_ROWS)
        const filters = [q ? `q=${JSON.stringify(q)}` : '', action ? `action=${action}` : ''].filter(Boolean).join(' ')
        const iso = (d: Date) => d.toISOString().replace(/\.\d{3}Z$/, 'Z')
        db.record('audit.export', 'audit_log', null, 'audit log', `${format}, ${iso(from)} to ${iso(to)}, ${entries.length} entries${filters ? `\nfilters: ${filters}` : ''}`)
        db.save()
        const headers: Record<string, string> = {
          'Content-Disposition': `attachment; filename="croncrow-audit-${ymd(from)}-${ymd(to)}.${format}"`,
          'Cache-Control': 'no-store',
          'X-Croncrow-Total': String(all.length),
          ...(all.length > EXPORT_MAX_ROWS ? { 'X-Croncrow-Truncated': 'true' } : {}),
        }
        if (format === 'csv') return new HttpResponse(auditCsv(entries), { headers: { ...headers, 'Content-Type': 'text/csv; charset=utf-8' } })
        return new HttpResponse(JSON.stringify(entries, null, 0), { headers: { ...headers, 'Content-Type': 'application/json' } })
      }),
    ),
  ]
}
