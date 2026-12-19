// Holiday calendars (0.9.0, docs/holidays.md): public holidays and freeze
// periods of a team, attached to jobs or covering the jobs of some tags,
// and an iCalendar import (a small reader of the cases the server reads).
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Calendar, CalendarBand, HolidayCalendar, HolidayCalendarInput, HolidayEntry, HolidayEntryInput, HolidayImportResult, Job, TeamRole } from '../lib/types'
import { isValidTag } from '../lib/filters'
import { HOLIDAY_LIMITS, entryProblem } from '../lib/holidays'
import type { MockDb } from './db'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const DAY = 86_400_000
const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/

export interface MockHolidayCalendar {
  id: number
  team_id: number
  name: string
  description: string
  timezone: string
  alert_freeze: boolean
  tags: string[]
  jobs: number[]
  entries: HolidayEntry[]
  created_by: string
  created_at: string
  updated_at: string
}

/** The offset of a zone from UTC at an instant, in milliseconds. */
function offset(zone: string, at: number): number {
  const parts = new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit' }).formatToParts(at)
  const get = (type: string) => Number(parts.find((p) => p.type === type)?.value)
  return Date.UTC(get('year'), get('month') - 1, get('day'), get('hour'), get('minute'), get('second')) - Math.floor(at / 1000) * 1000
}

/** The instant of a wall time ("2026-12-25" or "2026-12-25T08:00") in a zone. */
export function zoned(zone: string, wall: string): number {
  const [d, t = '00:00'] = wall.split('T')
  const [y, m, day] = d!.split('-').map(Number)
  const [h, mi] = t.split(':').map(Number)
  const guess = Date.UTC(y!, m! - 1, day!, h!, mi!)
  const first = guess - offset(zone, guess)
  return guess - offset(zone, first)
}

/** The wall date of an instant in a zone, "YYYY-MM-DD". */
function wallDate(zone: string, at: number): string {
  return new Date(at + offset(zone, at)).toISOString().slice(0, 10)
}

function wallDateTime(zone: string, at: number): string {
  return new Date(at + offset(zone, at)).toISOString().slice(0, 16)
}

export function initialHolidayCalendars(now: Date, email: string): MockHolidayCalendar[] {
  const at = new Date(now.getTime() - 30 * DAY).toISOString()
  const t = now.getTime()
  const paris = 'Europe/Paris'
  const year = now.getUTCFullYear()
  let next = 0
  const entry = (calendar: number, kind: HolidayEntry['kind'], label: string, start: string, end: string, source: HolidayEntry['source'] = 'manual'): HolidayEntry => ({
    id: ++next,
    calendar_id: calendar,
    kind,
    label,
    start,
    end,
    source,
    created_at: at,
  })
  const tomorrow = wallDate(paris, t + DAY)
  return [
    {
      id: 1,
      team_id: 1,
      name: 'France',
      description: 'Public holidays of the shop’s staff, and the release freezes.',
      timezone: paris,
      alert_freeze: true,
      tags: ['shop'],
      jobs: [],
      entries: [
        entry(1, 'holiday', 'New Year’s Day', `${year}-01-01`, `${year}-01-01`, 'ical'),
        entry(1, 'holiday', 'Labour Day', `${year}-05-01`, `${year}-05-01`, 'ical'),
        entry(1, 'holiday', 'Bastille Day', `${year}-07-14`, `${year}-07-14`, 'ical'),
        entry(1, 'holiday', 'Christmas Day', `${year}-12-25`, `${year}-12-25`, 'ical'),
        entry(1, 'holiday', 'Company day off', tomorrow, tomorrow),
        entry(1, 'freeze', 'End of year release freeze', wallDateTime(paris, t + 2 * DAY).slice(0, 11) + '18:00', wallDateTime(paris, t + 4 * DAY).slice(0, 11) + '08:00'),
      ],
      created_by: email,
      created_at: at,
      updated_at: at,
    },
    {
      id: 2,
      team_id: 1,
      name: 'Japan office',
      description: '',
      timezone: 'Asia/Tokyo',
      alert_freeze: false,
      tags: [],
      jobs: [10],
      entries: [
        entry(2, 'holiday', 'Golden Week', `${year}-05-03`, `${year}-05-05`),
        entry(2, 'holiday', 'Culture Day', `${year}-11-03`, `${year}-11-03`),
      ],
      created_by: email,
      created_at: at,
      updated_at: at,
    },
  ]
}

/** The jobs skipping holidays at first in the demo. */
export const INITIAL_SKIP_HOLIDAYS = new Set([2, 10])

const teamOfJob = (j: Job) => j.team_id ?? 1

/** Whether a calendar covers a job: of its team, attached or carrying one of its tags. */
function covers(c: MockHolidayCalendar, j: Job): boolean {
  return teamOfJob(j) === c.team_id && (c.jobs.includes(j.id) || c.tags.some((tag) => (j.effective_tags ?? []).includes(tag)))
}

/** Adds the holiday bands, the calendars of each job and the skipped starts to the calendar of the next hours. */
export function withHolidays(db: MockDb, calendar: Calendar): Calendar {
  const visible = new Set(sessionTeams(db).map((t) => t.id))
  const cals = (db.state.holidayCalendars ??= initialHolidayCalendars(db.now(), db.state.email)).filter((c) => visible.has(c.team_id))
  const from = Date.parse(calendar.from)
  const to = Date.parse(calendar.to)
  const bands: CalendarBand[] = []
  const used = new Set<number>()
  const jobs = new Map(db.jobs().map((j) => [j.id, j]))
  const isHoliday = (c: MockHolidayCalendar, at: number) => {
    const day = wallDate(c.timezone, at)
    return c.entries.some((e) => e.kind === 'holiday' && e.start <= day && day <= e.end)
  }
  const hosts = calendar.hosts.map((h) => ({
    ...h,
    jobs: h.jobs.map((cj) => {
      const job = jobs.get(cj.id)
      const mine = job ? cals.filter((c) => covers(c, job)) : []
      if (!mine.length) return cj
      mine.forEach((c) => used.add(c.id))
      const out = { ...cj, calendars: mine.map((c) => c.id) }
      if (!job?.skip_holidays || cj.frequent) return out
      const skipped = cj.runs.filter((r) => mine.some((c) => isHoliday(c, Date.parse(r))))
      return skipped.length ? { ...out, runs: cj.runs.filter((r) => !skipped.includes(r)), skipped } : out
    }),
  }))
  for (const c of cals.filter((x) => used.has(x.id))) {
    for (const e of c.entries) {
      const start = zoned(c.timezone, e.start)
      const end = e.kind === 'holiday' ? zoned(c.timezone, new Date(Date.parse(e.end) + DAY).toISOString().slice(0, 10)) : zoned(c.timezone, e.end)
      if (end <= from || start >= to) continue
      bands.push({ calendar_id: c.id, calendar: c.name, kind: e.kind, label: e.label, start: new Date(start).toISOString(), end: new Date(end).toISOString() })
    }
  }
  bands.sort((a, b) => a.start.localeCompare(b.start))
  return { ...calendar, hosts, holidays: bands }
}

/** Unfolds the lines of an iCalendar file. */
function unfold(text: string): string[] {
  return text.replace(/\r\n/g, '\n').replace(/\n[ \t]/g, '').split('\n')
}

/** Reads the all-day and dated events of an iCalendar file, and yearly ones from last year to five years ahead. */
export function readICal(text: string, now: Date): HolidayImportResult | string {
  if (!/BEGIN:VCALENDAR/i.test(text)) return 'not an iCalendar file'
  const result: HolidayImportResult = { holidays: [], events: 0, skipped: 0, skipped_reasons: {}, added: 0, dry_run: true }
  const skip = (reason: string) => {
    result.skipped++
    result.skipped_reasons[reason] = (result.skipped_reasons[reason] ?? 0) + 1
  }
  const year = now.getUTCFullYear()
  let event: Record<string, string> | null = null
  const seen = new Set<string>()
  for (const line of unfold(text)) {
    if (/^BEGIN:VEVENT$/i.test(line)) event = {}
    else if (/^END:VEVENT$/i.test(line) && event) {
      result.events++
      const date = (v = '') => /^(\d{4})(\d{2})(\d{2})/.exec(v)
      const s = date(event.DTSTART)
      if (!s) {
        skip('invalid')
        event = null
        continue
      }
      const e = date(event.DTEND)
      const start = Date.UTC(+s[1]!, +s[2]! - 1, +s[3]!)
      let last = e ? Date.UTC(+e[1]!, +e[2]! - 1, +e[3]!) - (event.DTSTART!.length === 8 ? DAY : 0) : start
      if (last < start) last = start
      const label = (event.SUMMARY ?? '').replace(/\\([,;\\])/g, '$1').replace(/\\n/gi, ' ').trim() || 'Holiday'
      const rule = event.RRULE ?? ''
      if (event.STATUS?.toUpperCase() === 'CANCELLED') skip('cancelled')
      else if (rule && !/FREQ=YEARLY/i.test(rule)) skip('recurrence')
      else {
        const years = rule ? Array.from({ length: 7 }, (_, i) => year - 1 + i).filter((y) => y >= +s[1]!) : [+s[1]!]
        for (const y of years) {
          const shift = Date.UTC(y, +s[2]! - 1, +s[3]!) - start
          const h = { start: new Date(start + shift).toISOString().slice(0, 10), end: new Date(last + shift).toISOString().slice(0, 10), label }
          const key = `${h.start}|${h.end}|${h.label}`
          if (seen.has(key)) continue
          seen.add(key)
          result.holidays.push(h)
        }
      }
      event = null
    } else if (event) {
      const m = /^([A-Za-z-]+)(;[^:]*)?:(.*)$/.exec(line)
      if (m) event[m[1]!.toUpperCase()] = m[3]!
    }
  }
  result.holidays.sort((a, b) => a.start.localeCompare(b.start))
  return result
}

export function holidayHandlers(db: MockDb, authed: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const list = () => (db.state.holidayCalendars ??= initialHolidayCalendars(db.now(), db.state.email))
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role
  const live = () => db.jobs().filter((j) => !j.removed)
  const view = (c: MockHolidayCalendar, withEntries = false): HolidayCalendar => {
    const jobs = live()
    const attached = c.jobs.map((id) => jobs.find((j) => j.id === id)).filter((j): j is Job => !!j && teamOfJob(j) === c.team_id)
    const { entries, jobs: _jobs, ...rest } = c
    void _jobs
    return {
      ...rest,
      jobs: attached.map((j) => ({ id: j.id, label: j.label, hostname: j.hostname, host_id: j.host_id })),
      holidays: entries.filter((e) => e.kind === 'holiday').length,
      freezes: entries.filter((e) => e.kind === 'freeze').length,
      ...(withEntries ? { entries: [...entries].sort((a, b) => a.start.localeCompare(b.start) || a.id - b.id) } : {}),
    }
  }
  /** The calendar of the request for a role: 404 when not seen, 403 below it. */
  const find = (id: number, need: TeamRole) => {
    const c = list().find((x) => x.id === id)
    const r = c ? role(c.team_id) : undefined
    if (!c || !r) return { error: error(404, 'holiday calendar not found') }
    if (RANK[r] < RANK[need]) return { error: error(403, 'your role in this team does not allow this') }
    return { calendar: c }
  }
  const touch = (c: MockHolidayCalendar) => {
    c.updated_at = db.now().toISOString()
    db.save()
  }
  const checkFields = (b: HolidayCalendarInput): string | null => {
    if (b.name !== undefined) {
      const name = b.name.trim()
      if (!name) return 'name is required'
      if ([...name].length > HOLIDAY_LIMITS.nameMax || CONTROL.test(name)) return `name must be at most ${HOLIDAY_LIMITS.nameMax} characters, without control characters`
    }
    if (b.description !== undefined && [...b.description].length > HOLIDAY_LIMITS.descriptionMax) return `description must be at most ${HOLIDAY_LIMITS.descriptionMax} characters`
    if (b.timezone !== undefined) {
      try {
        new Intl.DateTimeFormat('en', { timeZone: b.timezone })
      } catch {
        return 'unknown time zone'
      }
      if (b.timezone === 'Local' || !b.timezone) return 'unknown time zone'
    }
    if (b.tags !== undefined) {
      if (b.tags.length > HOLIDAY_LIMITS.tagsMax) return `at most ${HOLIDAY_LIMITS.tagsMax} tags`
      if (b.tags.some((t) => !isValidTag(t))) return 'invalid tag'
    }
    return null
  }
  const checkEntry = (b: HolidayEntryInput): string | null => {
    if (b.kind !== 'holiday' && b.kind !== 'freeze') return 'kind must be holiday or freeze'
    const label = (b.label ?? '').trim()
    if (!label || [...label].length > HOLIDAY_LIMITS.labelMax || CONTROL.test(label)) return `label is required, at most ${HOLIDAY_LIMITS.labelMax} characters`
    const problem = entryProblem(b.kind, b.start ?? '', b.end ?? '')
    return problem ? `invalid dates (${problem})` : null
  }
  let nextEntry = 1000
  return [
    http.get(
      '/api/holiday-calendars',
      authed(({ request }) => {
        const url = new URL(request.url)
        const team = url.searchParams.get('team')
        const job = url.searchParams.get('job')
        let out = list().filter((c) => role(c.team_id))
        if (team) {
          if (!role(Number(team))) return error(404, 'team not found')
          out = out.filter((c) => c.team_id === Number(team))
        }
        if (job) {
          const j = db.jobs().find((x) => x.id === Number(job))
          if (!j || !role(teamOfJob(j))) return error(404, 'job not found')
          out = out.filter((c) => covers(c, j))
        }
        return HttpResponse.json(out.sort((a, b) => a.name.localeCompare(b.name)).map((c) => view(c)))
      }),
    ),
    http.get(
      '/api/holiday-calendars/:id',
      authed(({ params }) => {
        const f = find(Number(params.id), 'viewer')
        return f.error ?? HttpResponse.json(view(f.calendar, true))
      }),
    ),
    http.post(
      '/api/holiday-calendars',
      authed(async ({ request }) => {
        const b = (await request.json()) as HolidayCalendarInput
        let team = b.team_id
        if (team === undefined) {
          const editable = sessionTeams(db).filter((t) => RANK[t.role] >= RANK.editor)
          if (editable.length !== 1) return error(400, 'team_id is required')
          team = editable[0]!.id
        }
        const r = role(team)
        if (!r) return error(404, 'team not found')
        if (RANK[r] < RANK.editor) return error(403, 'your role in this team does not allow this')
        if (b.name === undefined) return error(400, 'name is required')
        const bad = checkFields(b)
        if (bad) return error(400, bad)
        if (list().length >= HOLIDAY_LIMITS.max) return error(409, `too many calendars (at most ${HOLIDAY_LIMITS.max})`)
        const at = db.now().toISOString()
        const c: MockHolidayCalendar = {
          id: Math.max(0, ...list().map((x) => x.id)) + 1,
          team_id: team,
          name: b.name.trim(),
          description: (b.description ?? '').trim(),
          timezone: b.timezone || 'UTC',
          alert_freeze: b.alert_freeze ?? false,
          tags: [...new Set(b.tags ?? [])].sort(),
          jobs: [],
          entries: [],
          created_by: db.state.email,
          created_at: at,
          updated_at: at,
        }
        list().push(c)
        db.record('holiday_calendar.create', 'holiday_calendar', c.id, c.name)
        db.save()
        return HttpResponse.json(view(c, true), { status: 201 })
      }),
    ),
    http.patch(
      '/api/holiday-calendars/:id',
      authed(async ({ params, request }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const b = (await request.json()) as HolidayCalendarInput
        const bad = checkFields(b)
        if (bad) return error(400, bad)
        const c = f.calendar
        if (b.team_id !== undefined && b.team_id !== c.team_id) {
          const r = role(b.team_id)
          if (!r) return error(404, 'team not found')
          if (RANK[r] < RANK.editor) return error(403, 'your role in this team does not allow this')
          c.team_id = b.team_id
          c.jobs = []
        }
        if (b.name !== undefined) c.name = b.name.trim()
        if (b.description !== undefined) c.description = b.description.trim()
        if (b.timezone !== undefined) c.timezone = b.timezone
        if (b.alert_freeze !== undefined) c.alert_freeze = b.alert_freeze
        if (b.tags !== undefined) c.tags = [...new Set(b.tags)].sort()
        db.record('holiday_calendar.update', 'holiday_calendar', c.id, c.name)
        touch(c)
        return HttpResponse.json(view(c, true))
      }),
    ),
    http.delete(
      '/api/holiday-calendars/:id',
      authed(({ params }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        db.state.holidayCalendars = list().filter((x) => x !== f.calendar)
        db.record('holiday_calendar.delete', 'holiday_calendar', f.calendar.id, f.calendar.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/holiday-calendars/:id/entries',
      authed(async ({ params, request }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const b = (await request.json()) as HolidayEntryInput
        const bad = checkEntry(b)
        if (bad) return error(400, bad)
        if (f.calendar.entries.length >= HOLIDAY_LIMITS.entriesMax) return error(409, `too many entries in this calendar (at most ${HOLIDAY_LIMITS.entriesMax})`)
        const e: HolidayEntry = { id: ++nextEntry, calendar_id: f.calendar.id, kind: b.kind!, label: (b.label ?? '').trim(), start: b.start ?? '', end: b.end || (b.start ?? ''), source: 'manual', created_at: db.now().toISOString() }
        f.calendar.entries.push(e)
        db.record('holiday_calendar.entry_add', 'holiday_calendar', f.calendar.id, f.calendar.name)
        touch(f.calendar)
        return HttpResponse.json(e, { status: 201 })
      }),
    ),
    http.patch(
      '/api/holiday-calendars/:id/entries/:entry',
      authed(async ({ params, request }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const e = f.calendar.entries.find((x) => x.id === Number(params.entry))
        if (!e) return error(404, 'entry not found')
        const b = { ...e, ...((await request.json()) as Partial<HolidayEntryInput>) }
        const bad = checkEntry(b)
        if (bad) return error(400, bad)
        Object.assign(e, { label: (b.label ?? '').trim(), start: b.start ?? '', end: b.end || (b.start ?? '') })
        db.record('holiday_calendar.entry_update', 'holiday_calendar', f.calendar.id, f.calendar.name)
        touch(f.calendar)
        return HttpResponse.json(e)
      }),
    ),
    http.delete(
      '/api/holiday-calendars/:id/entries/:entry',
      authed(({ params }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const before = f.calendar.entries.length
        f.calendar.entries = f.calendar.entries.filter((x) => x.id !== Number(params.entry))
        if (f.calendar.entries.length === before) return error(404, 'entry not found')
        db.record('holiday_calendar.entry_delete', 'holiday_calendar', f.calendar.id, f.calendar.name)
        touch(f.calendar)
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/holiday-calendars/:id/import',
      authed(async ({ params, request }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const b = (await request.json()) as { content?: string; dry_run?: boolean; replace?: boolean }
        const content = b.content ?? ''
        if (new TextEncoder().encode(content).length > HOLIDAY_LIMITS.fileMax) return error(413, 'the file is too large (1 MB at most)')
        const read = readICal(content, db.now())
        if (typeof read === 'string') return error(400, read)
        if (b.dry_run) return HttpResponse.json(read)
        const c = f.calendar
        const kept = b.replace ? c.entries.filter((e) => e.source !== 'ical') : c.entries
        const have = new Set(kept.filter((e) => e.kind === 'holiday').map((e) => `${e.start}|${e.end}|${e.label}`))
        const fresh = read.holidays.filter((h) => !have.has(`${h.start}|${h.end}|${h.label}`))
        if (kept.length + fresh.length > HOLIDAY_LIMITS.entriesMax) return error(409, `too many entries in this calendar (at most ${HOLIDAY_LIMITS.entriesMax})`)
        const at = db.now().toISOString()
        c.entries = [...kept, ...fresh.map((h) => ({ id: ++nextEntry, calendar_id: c.id, kind: 'holiday' as const, ...h, source: 'ical' as const, created_at: at }))]
        db.record('holiday_calendar.import', 'holiday_calendar', c.id, c.name)
        touch(c)
        return HttpResponse.json({ ...read, added: fresh.length, dry_run: false })
      }),
    ),
    http.post(
      '/api/holiday-calendars/:id/jobs',
      authed(async ({ params, request }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        const { job_id } = (await request.json()) as { job_id?: number }
        const j = live().find((x) => x.id === job_id)
        if (!j || !role(teamOfJob(j))) return error(404, 'job not found')
        if (teamOfJob(j) !== f.calendar.team_id) return error(400, 'the job is not of the calendar’s team')
        if (!f.calendar.jobs.includes(j.id)) {
          if (f.calendar.jobs.length >= 1000) return error(409, "too many jobs attached to this calendar (at most 1000)")
          f.calendar.jobs.push(j.id)
          db.record('holiday_calendar.attach_job', 'holiday_calendar', f.calendar.id, f.calendar.name)
          touch(f.calendar)
        }
        return HttpResponse.json(view(f.calendar, true))
      }),
    ),
    http.delete(
      '/api/holiday-calendars/:id/jobs/:job',
      authed(({ params }) => {
        const f = find(Number(params.id), 'editor')
        if (f.error) return f.error
        f.calendar.jobs = f.calendar.jobs.filter((x) => x !== Number(params.job))
        db.record('holiday_calendar.detach_job', 'holiday_calendar', f.calendar.id, f.calendar.name)
        touch(f.calendar)
        return HttpResponse.json(view(f.calendar, true))
      }),
    ),
  ]
}
