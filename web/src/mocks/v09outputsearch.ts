// Output search (0.9.0, docs/search.md): words in the indexed first 64 KB,
// or a regular expression line by line over the whole output, with filters,
// pages and the scan budget, among the runs of the teams the account sees,
// as the server does. JavaScript regular expressions stand in for RE2: what
// RE2 refuses (backreferences, lookarounds) is refused here too.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Job, JobRef, OutputSearchLine, OutputSearchResult, OutputSearchRun, RunStatus } from '../lib/types'
import { isValidTag } from '../lib/filters'
import type { MockDb } from './db'
import { outputSnippet, searchWords } from './v04'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const DAY = 86_400_000
const PERIODS: Record<string, number> = { '24h': DAY, '7d': 7 * DAY, '30d': 30 * DAY, '90d': 90 * DAY, all: 0 }
const STATUSES: RunStatus[] = ['success', 'failed', 'missed', 'running', 'unknown']
/** The server's bounds (internal/store/outputsearch.go). */
export const OUTPUT_SEARCH_LIMITS = { query: 200, lines: 5, matchBytes: 16_384, shown: 300, indexed: 65_536, runs: 2000, bytes: 64 << 20 }
// eslint-disable-next-line no-control-regex
const ANSI = /\u001b(?:\[[ -?]*[@-~]|.)/g
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/g

/** Compiles a pattern like the server, or says why it is refused. */
export function compilePattern(pattern: string, ignoreCase: boolean): RegExp | string {
  if (!pattern) return 'the pattern is empty'
  if (pattern.length > OUTPUT_SEARCH_LIMITS.query) return 'a pattern is 200 characters at most'
  let source = pattern
  let flags = ignoreCase ? 'gi' : 'g'
  if (source.startsWith('(?i)')) {
    source = source.slice(4)
    flags = 'gi'
  }
  if (/\\[1-9]|\\k<|\(\?<?[=!]/.test(source)) return 'invalid pattern: invalid escape sequence or Perl syntax'
  try {
    return new RegExp(source, flags)
  } catch {
    return 'invalid pattern: missing closing )'
  }
}

/** A line without escape sequences, control characters turned into spaces. */
function cleanLine(line: string): string {
  return line.replace(ANSI, '').replace(CONTROL, ' ')
}

/** The matches of a line between U+0002 and U+0003, about 300 characters around the first one. */
function markLine(text: string, found: [number, number][]): string {
  let start = 0
  let end = text.length
  if (text.length > OUTPUT_SEARCH_LIMITS.shown) {
    start = Math.max(0, found[0]![0] - OUTPUT_SEARCH_LIMITS.shown / 3)
    end = Math.min(text.length, start + OUTPUT_SEARCH_LIMITS.shown)
  }
  let out = start > 0 ? '…' : ''
  let at = start
  for (const [a, b] of found) {
    if (a < at || b > end || a === b) continue
    out += `${text.slice(at, a)}\u0002${text.slice(a, b)}\u0003`
    at = b
  }
  return out + text.slice(at, end) + (end < text.length ? '…' : '')
}

/** The first matching lines of an output and how many lines match. */
export function matchLines(output: string, re: RegExp): { lines: OutputSearchLine[]; count: number } {
  const lines: OutputSearchLine[] = []
  let count = 0
  const all = output.split('\n')
  if (all.at(-1) === '') all.pop()
  all.forEach((raw, index) => {
    const text = cleanLine(raw).slice(0, OUTPUT_SEARCH_LIMITS.matchBytes)
    re.lastIndex = 0
    const found: [number, number][] = []
    for (const m of text.matchAll(re)) {
      found.push([m.index, m.index + m[0].length])
      if (found.length === 20) break
    }
    if (!found.length) return
    count++
    if (lines.length < OUTPUT_SEARCH_LIMITS.lines) lines.push({ line: index + 1, text: markLine(text, found) })
  })
  return { lines, count }
}

const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

export function outputSearchHandlers(db: MockDb, authed: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const ref = (job: Job): JobRef => ({ id: job.id, host_id: job.host_id, hostname: job.hostname, label: job.label, type: job.type })

  return [
    http.get(
      '/api/search/output',
      authed(({ request }) => {
        const url = new URL(request.url)
        const p = url.searchParams
        const mode = p.get('mode') || 'text'
        if (mode !== 'text' && mode !== 'regex') return error(400, 'mode must be text or regex')
        const raw = p.get('q') ?? ''
        const q = mode === 'text' ? raw.trim() : raw
        if (q.length > OUTPUT_SEARCH_LIMITS.query) return error(400, 'a search is 200 characters at most')
        const ignore = p.get('ignore_case') ?? ''
        if (!['', 'true', 'false'].includes(ignore)) return error(400, 'ignore_case must be true or false')
        const ids: Record<string, number> = {}
        for (const name of ['job', 'host', 'cursor']) {
          const v = p.get(name)
          if (v === null || v === '') continue
          if (!/^\d+$/.test(v) || Number(v) < 1) return error(400, `${name} must be an id`)
          ids[name] = Number(v)
        }
        const tag = (p.get('tag') ?? '').trim().toLowerCase()
        if (tag && !isValidTag(tag)) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        const status = p.get('status') ?? ''
        if (status && !STATUSES.includes(status as RunStatus)) return error(400, 'unknown status')
        const limit = Number(p.get('limit') || 20)
        if (!Number.isInteger(limit) || limit < 1 || limit > 50) return error(400, 'limit must be between 1 and 50')
        const period = p.get('period') || '7d'
        if (!(period in PERIODS)) return error(400, 'period must be 24h, 7d, 30d, 90d or all')
        const from = p.get('from') ? Date.parse(p.get('from')!) : null
        const to = p.get('to') ? Date.parse(p.get('to')!) : null
        if (Number.isNaN(from) || Number.isNaN(to)) return error(400, 'from and to must be RFC 3339 times')
        if (from !== null && to !== null && from >= to) return error(400, 'from must be before to')

        const out: OutputSearchResult = { query: q, mode, runs: [], next_cursor: null, truncated: false, scanned_runs: 0, scanned_bytes: 0 }
        let re: RegExp
        if (mode === 'regex') {
          const compiled = compilePattern(q, ignore === 'true')
          if (typeof compiled === 'string') return error(400, compiled)
          re = compiled
        } else {
          const words = searchWords(q)
          if (!words.length) return HttpResponse.json(out)
          re = new RegExp(words.map(escape).join('|'), 'gi')
        }

        // The teams the account sees, before any output is read.
        const teams = new Set(sessionTeams(db).map((t) => t.id))
        const now = db.now().getTime()
        const since = from ?? (to === null && PERIODS[period] ? now - PERIODS[period]! : null)
        const jobs = db
          .jobs()
          .filter((j) => teams.has(j.team_id ?? 1))
          .filter((j) => !ids.job || j.id === ids.job)
          .filter((j) => !ids.host || j.host_id === ids.host)
          .filter((j) => !tag || (j.effective_tags ?? j.tags ?? []).includes(tag))
        const runs = jobs
          .flatMap((job) => db.runsOf(job.id).map((run) => ({ job, run })))
          .filter(({ run }) => run.output !== '')
          .filter(({ run }) => !status || run.status === status)
          .filter(({ run }) => (since === null || Date.parse(run.started_at) >= since) && (to === null || Date.parse(run.started_at) < to))
          .filter(({ run }) => !ids.cursor || run.id < ids.cursor)
          .sort((a, b) => b.run.id - a.run.id)

        const hit = (job: Job, run: { id: number; started_at: string; status: RunStatus }, lines: OutputSearchLine[], count: number): OutputSearchRun => ({
          run_id: run.id,
          job: ref(job),
          started_at: run.started_at,
          status: run.status,
          lines,
          match_count: count,
        })
        if (mode === 'text') {
          const words = searchWords(q)
          for (const { job, run } of runs) {
            const indexed = run.output.slice(0, OUTPUT_SEARCH_LIMITS.indexed)
            const snippet = outputSnippet(indexed, words)
            if (snippet === null) continue
            if (out.runs.length === limit) {
              out.next_cursor = out.runs.at(-1)!.run_id
              break
            }
            const { lines, count } = matchLines(indexed, re)
            out.runs.push({ ...hit(job, run, lines, count), ...(lines.length ? {} : { snippet }) })
          }
          return HttpResponse.json(out)
        }
        let last = 0
        for (const { job, run } of runs) {
          if (out.scanned_runs === OUTPUT_SEARCH_LIMITS.runs) {
            out.truncated = true
            out.reason = 'runs'
            break
          }
          if (out.scanned_runs > 0 && out.scanned_bytes + run.output.length > OUTPUT_SEARCH_LIMITS.bytes) {
            out.truncated = true
            out.reason = 'bytes'
            break
          }
          out.scanned_runs++
          out.scanned_bytes += run.output.length
          last = run.id
          const { lines, count } = matchLines(run.output, re)
          if (!count) continue
          out.runs.push(hit(job, run, lines, count))
          if (out.runs.length === limit) {
            out.next_cursor = last
            break
          }
        }
        if (out.truncated && last) out.next_cursor = last
        return HttpResponse.json(out)
      }),
    ),
  ]
}
