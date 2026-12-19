// Live output (GET /api/runs/{id}/live, Server-Sent Events) and the
// resource usage of fully tracked runs (0.7.0, docs/api.md).
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { JobSettingsInput, LiveEnd } from '../lib/types'
import type { MockDb } from './db'
import type { RunRecord } from './fixtures'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const MB = 1024 * 1024

/** Fully tracked jobs whose agent is older than 0.7: no usage on their runs. */
const OLD_AGENT_JOBS = new Set([23])
/** Runs older than this index came from the agent before it was upgraded. */
const UPGRADED_AT = 20

/** A stable number in [0, 1) for a run, so the demo looks the same on every load. */
function noise(id: number, salt: number) {
  const x = Math.sin(id * 12.9898 + salt * 78.233) * 43758.5453
  return x - Math.floor(x)
}

/** Gives the finished runs of fully tracked jobs their CPU time, memory and disk I/O. */
export function withUsage(runs: Map<number, RunRecord[]>) {
  for (const [jobId, list] of runs) {
    if (OLD_AGENT_JOBS.has(jobId)) continue
    list.forEach((run, index) => {
      if (index >= UPGRADED_AT || run.source !== 'wrapper' || run.duration_ms === null) return
      if (run.status !== 'success' && run.status !== 'failed') return
      Object.assign(run, usageFor(run.id, run.duration_ms, jobId))
    })
  }
}

function usageFor(id: number, duration: number, jobId: number) {
  const busy = 0.2 + noise(id, 1) * 0.5
  return {
    cpu_user_ms: Math.round(duration * busy),
    cpu_system_ms: Math.round(duration * busy * (0.1 + noise(id, 2) * 0.2)),
    max_rss_bytes: Math.round((24 + jobId * 9 + noise(id, 3) * 40) * MB),
    io_read_bytes: Math.round(noise(id, 4) * 60 * MB),
    io_write_bytes: Math.round(noise(id, 5) * 18 * MB),
  }
}

/** Validates the resource thresholds of PATCH /api/jobs/{id} like the server: an error message, or null. */
export function usageLimitError(body: JobSettingsInput): string | null {
  const bad = (v: unknown, max: number) => v !== undefined && v !== null && (typeof v !== 'number' || !Number.isInteger(v) || v < 1 || v > max)
  if (bad(body.max_memory_mb, 1_048_576)) return 'max_memory_mb must be between 1 and 1048576, or null for none'
  if (bad(body.max_cpu_seconds, 2_592_000)) return 'max_cpu_seconds must be between 1 and 2592000, or null for none'
  return null
}

/** The pace of the demo stream; tests make it faster. */
export const liveTiming = { step: 450 }

const ESC = '\x1b['
/** What check-replication.sh prints while it runs. */
function liveLines(started: Date): string[] {
  const at = (s: number) => new Date(started.getTime() + s * 1000).toISOString().slice(11, 19)
  return [
    `${ESC}2m${at(0)}${ESC}0m checking replication on db-replica-1 (max lag 30s)\n`,
    `${ESC}2m${at(1)}${ESC}0m primary: pg-main-1, wal position 3A/9F02C1D8\n`,
    `${ESC}2m${at(1)}${ESC}0m replica: streaming, wal position 3A/9F02A000\n`,
    `${ESC}2m${at(2)}${ESC}0m lag: ${ESC}32m0.4s${ESC}0m\n`,
    `${ESC}2m${at(3)}${ESC}0m checking slot ${ESC}1mreplica_1${ESC}0m…\n`,
    `${ESC}2m${at(3)}${ESC}0m slot active, retained wal: 112 MB\n`,
    `${ESC}2m${at(4)}${ESC}0m ${ESC}33mWARN${ESC}0m slot replica_2 inactive for 4m12s\n`,
    `${ESC}2m${at(5)}${ESC}0m checking archive_command…\n`,
    `${ESC}2m${at(6)}${ESC}0m last archived: 0000000100003A000000009E (6s ago)\n`,
    `${ESC}2m${at(7)}${ESC}0m ${ESC}32mOK${ESC}0m replication healthy\n`,
  ]
}

const encoder = new TextEncoder()
const bytes = (s: string) => encoder.encode(s).length

/** When each running run's demo stream started, per database. */
const streams = new WeakMap<MockDb, Map<number, number>>()

const SSE_HEADERS = { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' }

function endEvent(run: RunRecord): string {
  const end: LiveEnd = { status: run.status, exit_code: run.exit_code, ended_at: run.ended_at, duration_ms: run.duration_ms }
  return `event: end\ndata: ${JSON.stringify(end)}\n\n`
}

export function v07LiveHandlers(db: MockDb, authed: Wrap) {
  const find = (runId: number) => {
    for (const job of db.jobs()) {
      const run = db.runsOf(job.id).find((r) => r.id === runId)
      if (run) return { job, run }
    }
    return null
  }

  return [
    http.get(
      '/api/runs/:id/live',
      authed(({ params, request }) => {
        const runId = Number(params.id)
        const found = find(runId)
        if (!found) return HttpResponse.json({ error: 'run not found' }, { status: 404 })
        const { job, run } = found
        if (run.status !== 'running') return new HttpResponse(`retry: 3000\n\n${endEvent(run)}`, { headers: SSE_HEADERS })

        let started = streams.get(db)?.get(runId)
        if (started === undefined) {
          started = Date.now()
          if (!streams.has(db)) streams.set(db, new Map())
          streams.get(db)!.set(runId, started)
        }
        const lines = ['', ...liveLines(new Date(run.started_at))]
        const offsets: number[] = []
        lines.reduce((sum, line) => {
          offsets.push(sum + bytes(line))
          return sum + bytes(line)
        }, 0)
        // Resume after the last event the browser got ("<offset>-<markers>").
        const last = Number((request.headers.get('Last-Event-ID') ?? '').split('-')[0]) || 0
        let next = offsets.findIndex((end, i) => i > 0 && end > last)
        if (next < 0) next = lines.length
        const step = liveTiming.step
        let timer: ReturnType<typeof setInterval> | undefined

        const stream = new ReadableStream<Uint8Array>({
          start(controller) {
            const send = (text: string) => {
              try {
                controller.enqueue(encoder.encode(text))
              } catch {
                clearInterval(timer)
              }
            }
            send('retry: 3000\n\n')
            const tick = () => {
              const elapsed = Date.now() - started
              while (next < lines.length && elapsed >= next * step) {
                send(`id: ${offsets[next]}-0\nevent: output\ndata: ${JSON.stringify({ text: lines[next] })}\n\n`)
                next++
              }
              if (next >= lines.length && elapsed >= lines.length * step) {
                clearInterval(timer)
                finish(db, job.id, run, lines.join(''))
                send(endEvent(run))
                try {
                  controller.close()
                } catch {
                  // Already closed by the browser.
                }
              }
            }
            tick()
            timer = setInterval(tick, Math.max(10, Math.floor(step / 3)))
          },
          cancel() {
            clearInterval(timer)
          },
        })
        return new HttpResponse(stream, { headers: SSE_HEADERS })
      }),
    ),
  ]
}

/** The demo run ends: it succeeds, with its output and usage, as the agent's final event would leave it. */
function finish(db: MockDb, jobId: number, run: RunRecord, output: string) {
  if (run.status !== 'running') return
  const ended = new Date(Math.max(db.now().getTime(), new Date(run.started_at).getTime() + 1000))
  const duration = ended.getTime() - new Date(run.started_at).getTime()
  Object.assign(run, {
    status: 'success',
    exit_code: 0,
    ended_at: ended.toISOString(),
    duration_ms: duration,
    output,
    output_size: bytes(output),
    ...usageFor(run.id, duration, jobId),
  })
  streams.get(db)?.delete(run.id)
}
