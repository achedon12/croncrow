// Mock of the notification extras: webhook body templates and headers, and
// the weekly digest (docs/api.md). The server renders Go templates; the
// mock understands the common subset (fields, json/upper/lower/default,
// if/with/range/else/end, eq/ne/not), enough for the demo and the tests.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Channel, Settings } from '../lib/types'
import type { MockDb } from './db'

const MASK = '••••'
const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function headerLines(value: string): [string, string][] {
  return value
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => {
      const at = line.indexOf(':')
      return at < 0 ? [line, ''] : [line.slice(0, at).trim(), line.slice(at + 1).trim()]
    })
}

/** Header values are secrets: each is masked, the names stay readable. */
export function maskHeaders(value: string): string {
  return headerLines(value)
    .map(([name]) => `${name}: ${MASK}`)
    .join('\n')
}

/** Masked header values sent back keep the stored ones, matched by name. */
export function restoreHeaders(value: string, stored: string): string {
  const old = new Map(headerLines(stored).map(([name, v]) => [name.toLowerCase(), v]))
  return headerLines(value)
    .map(([name, v]) => `${name}: ${v === MASK ? (old.get(name.toLowerCase()) ?? '') : v}`)
    .join('\n')
}

export function maskChannelHeaders(channel: Channel): Channel {
  if (!channel.config.headers) return channel
  return { ...channel, config: { ...channel.config, headers: maskHeaders(channel.config.headers) } }
}

/** The settings as the server returns them, with the next digest time. */
export function settingsView(settings: Settings, now: Date): Settings {
  const weekday = settings.digest_weekday ?? 1
  const hour = settings.digest_hour ?? 8
  // The mock counts in UTC whatever the zone: close enough for the demo.
  const next = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), hour))
  next.setUTCDate(next.getUTCDate() + ((weekday - next.getUTCDay() + 7) % 7))
  if (next <= now) next.setUTCDate(next.getUTCDate() + 7)
  return { digest_weekday: weekday, digest_hour: hour, digest_timezone: 'UTC', digest_last_sent_at: null, ...settings, digest_next_at: next.toISOString() }
}

type Value = string | number | null | Value[] | { [key: string]: Value }

/** Sample data of each event, like the server's. */
export function sampleData(event: string, now: Date): Record<string, Value> {
  const iso = (d: Date) => d.toISOString().replace(/\.\d+Z$/, 'Z')
  const started = new Date(now.getTime() - 95_000)
  const base: Record<string, Value> = {
    event,
    title: 'backup failed on db-1',
    message: 'backup failed with exit code 1.\nHost: db-1\nSchedule: 30 3 * * *',
    host: 'db-1',
    url: 'https://croncrow.example.com/jobs/12',
    server_url: 'https://croncrow.example.com',
    time: iso(now),
    job_id: 12,
    job_label: 'backup',
    job_type: 'cron',
    schedule: '30 3 * * *',
    status: 'failed',
    exit_code: 1,
    started_at: iso(started),
    ended_at: iso(now),
    duration_ms: 95_000,
    duration: '1m35s',
    digest: null,
  }
  const none = { job_id: null, job_label: '', job_type: '', schedule: '', status: '', exit_code: null, started_at: '', ended_at: '', duration_ms: null, duration: '' }
  switch (event) {
    case 'failure':
      return base
    case 'missed':
      return { ...base, title: 'backup missed a run on db-1', status: 'missed', exit_code: null, ended_at: '', duration_ms: null, duration: '' }
    case 'recovered':
      return { ...base, title: 'backup recovered on db-1', status: 'success', exit_code: 0 }
    case 'duration':
      return { ...base, title: 'backup was unusually slow on db-1', status: 'success', exit_code: 0 }
    case 'host_offline':
      return { ...base, ...none, title: 'db-1 is offline', message: 'No heartbeat from db-1.', url: 'https://croncrow.example.com/hosts/3' }
    case 'digest':
      return {
        ...base,
        ...none,
        host: '',
        title: 'Weekly digest',
        message: 'Past 7 days: 1204 runs, 4 failures, 1 missed run.',
        url: 'https://croncrow.example.com/',
        digest: {
          from: iso(new Date(now.getTime() - 7 * 86_400_000)),
          to: iso(now),
          runs: 1204,
          failures: 4,
          missed: 1,
          silenced: 2,
          top_failing: [
            { job_id: 12, job_label: 'backup', host: 'db-1', failures: 3 },
            { job_id: 30, job_label: 'nightly-report', host: '', failures: 1 },
          ],
          slowest: [{ job_id: 7, job_label: 'vacuum', host: 'db-1', longest_ms: 3_720_000, longest: '1h2m0s', median_ms: 2_400_000, median: '40m0s' }],
          offline_hosts: [{ host_id: 3, host: 'web-2', times: 2 }],
        },
      }
    default:
      return { ...base, ...none, host: '', title: 'Croncrow test notification', message: 'If you can read this, the channel works.', url: 'https://croncrow.example.com/alerts' }
  }
}

type Node =
  | { kind: 'text'; text: string }
  | { kind: 'expr'; expr: string }
  | { kind: 'block'; word: 'if' | 'with' | 'range'; expr: string; body: Node[]; otherwise: Node[] }

class TemplateError extends Error {}

function parse(source: string): Node[] {
  const parts = source.split(/\{\{-?\s*([\s\S]*?)\s*-?\}\}/)
  if (parts.some((part, i) => i % 2 === 0 && part.includes('{{'))) throw new TemplateError('template: body: unclosed action')
  let pos = 0
  const list = (stop: boolean, inRange = false): { nodes: Node[]; end: 'end' | 'else' | null } => {
    const nodes: Node[] = []
    while (pos < parts.length) {
      const part = parts[pos]!
      const isAction = pos % 2 === 1
      pos++
      if (!isAction) {
        if (part) nodes.push({ kind: 'text', text: part })
        continue
      }
      const [word, ...rest] = part.split(/\s+/)
      // One range level, without with or variables inside, like the server.
      if (inRange && word === 'range') throw new TemplateError('template: a range cannot contain another range')
      if (inRange && word === 'with') throw new TemplateError('template: with is not available inside a range')
      if ((inRange || word === 'range') && /\$\w*\s*:?=/.test(part)) {
        throw new TemplateError('template: variables ($x := …) are not available in or inside a range')
      }
      if (word === 'end' || word === 'else') {
        if (!stop) throw new TemplateError(`template: body: unexpected {{${word}}}`)
        return { nodes, end: word }
      }
      if (word === 'if' || word === 'with' || word === 'range') {
        const nested = inRange || word === 'range'
        const body = list(true, nested)
        const otherwise = body.end === 'else' ? list(true, nested) : { nodes: [], end: 'end' as const }
        if (!body.end || !otherwise.end) throw new TemplateError('template: body: unexpected EOF')
        nodes.push({ kind: 'block', word, expr: rest.join(' '), body: body.nodes, otherwise: otherwise.nodes })
        continue
      }
      if (word === 'define' || word === 'block' || word === 'template') throw new TemplateError('template: define and block are not available')
      nodes.push({ kind: 'expr', expr: part })
    }
    if (stop) throw new TemplateError('template: body: unexpected EOF')
    return { nodes, end: null }
  }
  return list(false).nodes
}

function words(expr: string): string[] {
  return expr.match(/"(?:[^"\\]|\\.)*"|\S+/g) ?? []
}

function lookup(path: string, dot: Value, root: Value): Value {
  let value = path.startsWith('$') ? root : dot
  for (const key of path.replace(/^\$/, '').split('.').filter(Boolean)) {
    if (value === null || typeof value !== 'object' || Array.isArray(value)) throw new TemplateError(`template: body: can't evaluate field ${key}`)
    if (!(key in value)) throw new TemplateError(`template: body: map has no entry for key "${key}"`)
    value = value[key]!
  }
  return value
}

function evaluate(expr: string, dot: Value, root: Value): Value {
  const [head, ...args] = words(expr)
  const arg = (word: string): Value => {
    if (word.startsWith('"')) return JSON.parse(word) as string
    if (/^-?\d+$/.test(word)) return Number(word)
    if (word.startsWith('.') || word.startsWith('$')) return lookup(word, dot, root)
    throw new TemplateError(`template: body: function "${word}" not defined`)
  }
  if (!head) throw new TemplateError('template: body: missing value for command')
  if (head.startsWith('(')) throw new TemplateError('template: the demo previews simple templates only')
  const empty = (v: Value) => v === null || v === '' || v === 0
  switch (head) {
    case 'json':
      return JSON.stringify(arg(args[0] ?? ''))
    case 'upper':
      return String(arg(args[0] ?? '')).toUpperCase()
    case 'lower':
      return String(arg(args[0] ?? '')).toLowerCase()
    case 'default': {
      const value = arg(args[1] ?? '')
      return empty(value) ? arg(args[0] ?? '') : value
    }
    case 'eq':
      return String(arg(args[0] ?? '') === arg(args[1] ?? ''))
    case 'ne':
      return String(arg(args[0] ?? '') !== arg(args[1] ?? ''))
    case 'not':
      return String(empty(arg(args[0] ?? '')))
    case 'call':
    case 'printf':
      throw new TemplateError(`${head} is not available in templates`)
  }
  if (args.length) throw new TemplateError(`template: body: function "${head}" not defined`)
  return arg(head)
}

const truthy = (v: Value) => !(v === null || v === '' || v === 0 || v === 'false' || (Array.isArray(v) && v.length === 0))

function print(v: Value): string {
  if (v === null) return '<no value>'
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}

function run(nodes: Node[], dot: Value, root: Value, out: string[]) {
  for (const node of nodes) {
    if (node.kind === 'text') out.push(node.text)
    else if (node.kind === 'expr') out.push(print(evaluate(node.expr, dot, root)))
    else if (node.word === 'range') {
      const field = node.expr.split('.').at(-1) ?? ''
      if (!['top_failing', 'slowest', 'offline_hosts'].includes(field)) {
        throw new TemplateError('template: range only works over .digest.top_failing, .digest.slowest and .digest.offline_hosts')
      }
      const list = evaluate(node.expr, dot, root)
      if (Array.isArray(list) && list.length) for (const item of list) run(node.body, item, root, out)
      else run(node.otherwise, dot, root, out)
    } else {
      const value = evaluate(node.expr, dot, root)
      if (truthy(value)) run(node.body, node.word === 'with' ? value : dot, root, out)
      else run(node.otherwise, dot, root, out)
    }
  }
}

/** Renders a template on sample data, or says what is wrong with it. */
export function renderTemplate(template: string, contentType: string, event: string, now: Date): { body: string } | { error: string } {
  try {
    const data = sampleData(event, now)
    const out: string[] = []
    run(parse(template), data, data, out)
    const body = out.join('')
    if (/^application\/(?:[\w.-]+\+)?json\b/i.test(contentType)) {
      try {
        JSON.parse(body)
      } catch (err) {
        return { error: `the rendered body is not valid JSON: ${(err as Error).message}` }
      }
    }
    return { body }
  } catch (err) {
    return { error: (err as Error).message }
  }
}

type Resolver = HttpResponseResolver<Record<string, string>, never>

/** Preview of webhook templates and "send now" of the digest. */
export function notifyHandlers(db: MockDb, authed: (resolver: Resolver) => Resolver) {
  return [
    http.post(
      '/api/channels/preview',
      authed(async ({ request }) => {
        const body = (await request.json()) as { template?: string; content_type?: string; event?: string }
        if (!body.template?.trim()) return error(400, 'template is empty')
        const contentType = body.content_type?.trim() || 'application/json'
        const result = renderTemplate(body.template, contentType, body.event || 'failure', db.now())
        if ('error' in result) return error(400, result.error)
        return HttpResponse.json({ body: result.body, content_type: contentType })
      }),
    ),
    http.post(
      '/api/digest/send',
      authed(() => {
        const channels = db.state.channels.filter((c) => c.enabled && c.events.includes('digest'))
        const failed = channels
          .filter((c) => c.type === 'email' && !db.state.settings.smtp_configured)
          .map((c) => ({ id: c.id, name: c.name, error: 'email is not configured on the server (CRONCROW_SMTP_HOST and CRONCROW_SMTP_FROM)' }))
        return HttpResponse.json({ sent: channels.length - failed.length, failed })
      }),
    ),
  ]
}
