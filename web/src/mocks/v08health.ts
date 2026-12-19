// Host health (0.8.0, docs/host-health.md): demo reports of the fixtures'
// first hosts, as an agent 0.8 sends them, their samples over a range, and
// the disk alert threshold. The other hosts run older agents: no health.
// The disk forecasts and their alert (0.9.0) are fitted on the samples
// like the server does.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { DiskForecast, HealthRange, HealthSample, Host, HostHealth } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const GB = 1024 ** 3
const MIN = 60_000
const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

interface Seed {
  disks: { mount: string; fs_type: string; total: number; used: number }[]
  memory: number
  cpus: number
  /** Typical load and memory use, in percent. */
  load: number
  mem: number
}

const SEEDS: Record<number, Seed> = {
  1: {
    disks: [
      { mount: '/', fs_type: 'ext4', total: 40 * GB, used: 0.46 },
      { mount: '/boot/efi', fs_type: 'vfat', total: 0.5 * GB, used: 0.06 },
    ],
    memory: 4 * GB,
    cpus: 2,
    load: 0.4,
    mem: 58,
  },
  2: {
    disks: [
      { mount: '/', fs_type: 'ext4', total: 60 * GB, used: 0.52 },
      { mount: '/var/lib/postgresql', fs_type: 'xfs', total: 500 * GB, used: 0.92 },
    ],
    memory: 16 * GB,
    cpus: 8,
    load: 2.1,
    mem: 71,
  },
  3: {
    disks: [
      { mount: '/', fs_type: 'ext4', total: 30 * GB, used: 0.38 },
      { mount: '/srv/backups', fs_type: 'btrfs', total: 4000 * GB, used: 0.67 },
    ],
    memory: 2 * GB,
    cpus: 4,
    load: 0.9,
    mem: 44,
  },
}

/** Where a host's thresholds start: db-1 alerts, its database disk being over. */
const THRESHOLDS: Record<number, number> = { 2: 90 }

/** Where a host's disk forecast alert starts: db-1's database disk fills up within it. */
const FORECAST_DAYS: Record<number, number> = { 2: 30 }

const RANGES: Record<HealthRange, { span: number; step: number }> = {
  '24h': { span: 24 * 60 * MIN, step: 5 * MIN },
  '7d': { span: 7 * 24 * 60 * MIN, step: 30 * MIN },
  '30d': { span: 30 * 24 * 60 * MIN, step: 120 * MIN },
}

const round = (v: number, digits = 1) => Math.round(v * 10 ** digits) / 10 ** digits
/** A daily wave, so the charts look like a real host's. */
const wave = (t: number, id: number) => Math.sin((t / (24 * 60 * MIN)) * 2 * Math.PI + id) * 0.5 + 0.5

function sampleAt(id: number, seed: Seed, t: number, now: number): HealthSample {
  const ago = (now - t) / (24 * 60 * MIN)
  const disks: Record<string, number> = {}
  // Disks fill up slowly: a little less full the further back.
  for (const d of seed.disks) disks[d.mount] = round(Math.max(1, d.used * 100 - ago * 0.15 * (id + 1)))
  const w = wave(t, id)
  const load1 = round(seed.load * (0.4 + w * 1.4), 2)
  return {
    at: new Date(t).toISOString(),
    disks,
    memory_percent: round(seed.mem - 8 + w * 16),
    swap_percent: round(2 + w * 3),
    load1,
    load5: round(load1 * 0.9, 2),
    load15: round(load1 * 0.8, 2),
  }
}

function latest(id: number, seed: Seed, now: number): HostHealth {
  const s = sampleAt(id, seed, now, now)
  const avail = Math.round(seed.memory * (1 - (s.memory_percent ?? 0) / 100))
  return {
    at: new Date(now - 40_000).toISOString(),
    disks: seed.disks.map((d) => {
      const percent = s.disks[d.mount]!
      const used = Math.round((d.total * percent) / 100)
      return { mount: d.mount, fs_type: d.fs_type, total_bytes: d.total, used_bytes: used, available_bytes: d.total - used, used_percent: percent }
    }),
    memory_total_bytes: seed.memory,
    memory_available_bytes: avail,
    memory_percent: s.memory_percent,
    swap_total_bytes: 2 * GB,
    swap_free_bytes: Math.round(2 * GB * (1 - (s.swap_percent ?? 0) / 100)),
    swap_percent: s.swap_percent,
    load1: s.load1,
    load5: s.load5,
    load15: s.load15,
    cpus: seed.cpus,
  }
}

const DAY = 24 * 60 * MIN

/** The server's forecast (internal/store/forecast.go): a least-squares line through the samples. */
function forecast(mount: string, disk: HostHealth['disks'][number], samples: HealthSample[], at: number): DiskForecast {
  const points = samples.filter((s) => s.disks[mount] !== undefined).map((s) => ({ t: new Date(s.at).getTime(), v: s.disks[mount]! }))
  const used = disk.used_percent
  const out: DiskForecast = {
    mount,
    status: 'unknown',
    used_percent: used,
    growth_percent_per_day: null,
    growth_bytes_per_day: null,
    days_left: null,
    full_at: null,
    r2: null,
    points: points.length,
    since: points[0] ? new Date(points[0].t).toISOString() : null,
    alerting: false,
  }
  if (points.length < 12 || points[points.length - 1]!.t - points[0]!.t < 6 * 60 * MIN) return out
  const tl = points[points.length - 1]!.t
  const xs = points.map((p) => (p.t - tl) / DAY)
  const mx = xs.reduce((a, b) => a + b, 0) / xs.length
  const my = points.reduce((a, p) => a + p.v, 0) / points.length
  let sxx = 0
  let sxy = 0
  let syy = 0
  points.forEach((p, i) => {
    sxx += (xs[i]! - mx) ** 2
    sxy += (xs[i]! - mx) * (p.v - my)
    syy += (p.v - my) ** 2
  })
  const slope = sxy / sxx
  out.r2 = syy === 0 ? 1 : round((sxy * sxy) / (sxx * syy), 3)
  out.growth_percent_per_day = round(slope, 3)
  out.growth_bytes_per_day = Math.round((slope / 100) * disk.total_bytes)
  if (used >= 99.95) return { ...out, status: 'full', days_left: 0, full_at: new Date(at).toISOString() }
  if (slope <= 0) return { ...out, status: 'not_filling' }
  const days = (100 - used) / slope
  if (days > 365) return { ...out, status: 'filling' }
  return { ...out, status: 'filling', days_left: round(days), full_at: new Date(at + days * DAY).toISOString() }
}

const thresholds = new WeakMap<MockDb, Map<number, number | null>>()
const forecastDays = new WeakMap<MockDb, Map<number, number | null>>()

export function v08HealthHandlers(db: MockDb, authed: Wrap) {
  if (!thresholds.has(db)) thresholds.set(db, new Map(Object.entries(THRESHOLDS).map(([k, v]) => [Number(k), v])))
  const limits = thresholds.get(db)!
  if (!forecastDays.has(db)) forecastDays.set(db, new Map(Object.entries(FORECAST_DAYS).map(([k, v]) => [Number(k), v])))
  const days = forecastDays.get(db)!
  const fields = (host: Host) => {
    const seed = SEEDS[host.id]
    const percent = limits.get(host.id) ?? null
    const forecast_days = days.get(host.id) ?? null
    if (!seed || host.ssh) return { health_at: null, disk_alert_percent: percent, disk_alerting: false, disk_forecast_days: forecast_days }
    const now = db.now().getTime()
    const report = latest(host.id, seed, now)
    return {
      health_at: report.at,
      disk_alert_percent: percent,
      disk_alerting: percent !== null && report.disks.some((d) => d.used_percent >= percent),
      disk_forecast_days: forecast_days,
    }
  }
  const samplesOf = (id: number, seed: Seed, range: HealthRange, now: number) => {
    const { span, step } = RANGES[range]
    const samples: HealthSample[] = []
    for (let t = Math.ceil((now - span) / step) * step; t <= now; t += step) samples.push(sampleAt(id, seed, t, now))
    return samples
  }
  /** The forecasts over a window; alerting as the monitor would have left it (under the days, a good fit). */
  const forecastsOf = (host: Host, seed: Seed, window: HealthRange, now: number): DiskForecast[] => {
    const report = latest(host.id, seed, now)
    const samples = samplesOf(host.id, seed, window, now)
    const alertSamples = window === '7d' ? samples : samplesOf(host.id, seed, '7d', now)
    const limit = days.get(host.id) ?? null
    return report.disks.map((d) => {
      const f = forecast(d.mount, d, samples, now)
      const a = forecast(d.mount, d, alertSamples, now)
      const alerting = limit !== null && a.days_left !== null && a.days_left < limit && (a.status === 'full' || (a.r2 ?? 0) >= 0.5)
      return { ...f, alerting }
    })
  }
  return [
    http.get(
      '/api/hosts/:id/health',
      authed(({ params, request }) => {
        const host = db.host(Number(params.id))
        if (!host) return error(404, 'host not found')
        const query = new URL(request.url).searchParams
        const range = (query.get('range') || '24h') as HealthRange
        if (!RANGES[range]) return error(400, 'range must be 24h, 7d or 30d')
        const window = (query.get('forecast_window') || '7d') as HealthRange
        if (!RANGES[window]) return error(400, 'forecast_window must be 24h, 7d or 30d')
        const seed = SEEDS[host.id]
        const f = fields(host)
        const base = { range, forecast_window: window, disk_alert_percent: f.disk_alert_percent, disk_forecast_days: f.disk_forecast_days }
        if (!seed || host.ssh) return HttpResponse.json({ ...base, latest: null, samples: [], disk_alerting: false, forecasts: [] })
        const now = db.now().getTime()
        return HttpResponse.json({
          ...base,
          latest: latest(host.id, seed, now),
          samples: samplesOf(host.id, seed, range, now),
          disk_alerting: f.disk_alerting,
          forecasts: forecastsOf(host, seed, window, now),
        })
      }),
    ),
    http.get(
      '/api/hosts/:id',
      authed(({ params }) => {
        const host = db.host(Number(params.id))
        if (!host) return undefined
        const seed = SEEDS[host.id]
        const health = seed && !host.ssh ? latest(host.id, seed, db.now().getTime()) : undefined
        return HttpResponse.json({ ...host, ...fields(host), ...(health ? { health } : {}) })
      }),
    ),
    // The disk alert threshold and the disk forecast alert; the other changes of a host go on to its own route.
    http.patch(
      '/api/hosts/:id',
      authed(async ({ params, request }) => {
        const host = db.host(Number(params.id))
        if (!host) return undefined
        const body = (await request.clone().json()) as Record<string, unknown>
        if (!('disk_alert_percent' in body) && !('disk_forecast_days' in body)) return undefined
        const whole = (v: unknown, max: number) => v === null || (typeof v === 'number' && Number.isInteger(v) && v >= 1 && v <= max)
        if ('disk_alert_percent' in body && !whole(body.disk_alert_percent, 99)) {
          return error(400, 'disk_alert_percent must be a whole percentage from 1 to 99, or null')
        }
        if ('disk_forecast_days' in body && !whole(body.disk_forecast_days, 90)) {
          return error(400, 'disk_forecast_days must be a whole number of days from 1 to 90, or null')
        }
        if ('disk_alert_percent' in body) limits.set(host.id, body.disk_alert_percent as number | null)
        if ('disk_forecast_days' in body) days.set(host.id, body.disk_forecast_days as number | null)
        if ('tags' in body || 'team_id' in body) return undefined
        const { jobs: _jobs, ...rest } = host
        return HttpResponse.json({ ...rest, ...fields(rest) })
      }),
    ),
  ]
}
