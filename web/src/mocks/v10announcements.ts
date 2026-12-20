// Status page announcements (1.0.0, docs/status-pages.md#announcements):
// incidents with their updates and planned maintenance, posted on a status
// page by the editors of its team, like the server does. The demo page has
// a resolved incident, a completed maintenance and an upcoming one.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type {
  Actor,
  AnnouncementUpdate,
  AnnouncementUpdateInput,
  IncidentAnnouncementState,
  StatusAnnouncement,
  StatusAnnouncementInput,
} from '../lib/types'
import { ANNOUNCEMENT_TEXT_MAX, ANNOUNCEMENT_TITLE_MAX, MAINTENANCE_MAX_DAYS } from '../lib/limits'
import type { MockDb } from './db'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** An announcement as kept in the demo's state: its state is worked out at each request. */
export type MockAnnouncement = Omit<StatusAnnouncement, 'state' | 'active'> & { incident_state: IncidentAnnouncementState | '' }

const PER_PAGE_MAX = 200
const UPDATES_MAX = 50
const DAY = 86_400_000
const STATES: IncidentAnnouncementState[] = ['investigating', 'identified', 'monitoring', 'resolved']
// eslint-disable-next-line no-control-regex
const LINE_CONTROL = /[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/
// eslint-disable-next-line no-control-regex
const TEXT_CONTROL = /[\u0000-\u0008\u000b-\u001f\u007f\u202a-\u202e\u2066-\u2069]/

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function seed(db: MockDb): MockAnnouncement[] {
  const now = db.now().getTime()
  const at = (ms: number) => {
    const d = new Date(now + ms)
    d.setUTCSeconds(0, 0)
    return d.toISOString()
  }
  const ops: Actor = { kind: 'user', name: 'oncall@example.com' }
  const admin: Actor = { kind: 'user', name: 'admin@example.com' }
  const update = (id: number, state: IncidentAnnouncementState, ms: number, body: string): AnnouncementUpdate => ({ id, state, body, author: ops, created_at: at(ms) })
  return [
    {
      id: 1,
      page_id: 1,
      kind: 'maintenance',
      title: 'Database upgrade',
      body: 'The shop is read only while the database moves to PostgreSQL 17. Orders placed before are not affected.',
      incident_state: '',
      starts_at: at(-5 * DAY - 2 * 3_600_000),
      ends_at: at(-5 * DAY),
      resolved_at: null,
      author: admin,
      created_at: at(-9 * DAY),
      updated_at: at(-9 * DAY),
      updates: [],
    },
    {
      id: 2,
      page_id: 1,
      kind: 'incident',
      title: 'Nightly backups delayed',
      body: '',
      incident_state: 'resolved',
      starts_at: null,
      ends_at: null,
      resolved_at: at(-2 * DAY + 95 * 60_000),
      author: ops,
      created_at: at(-2 * DAY),
      updated_at: at(-2 * DAY + 95 * 60_000),
      updates: [
        update(1, 'investigating', -2 * DAY, 'Last night’s database backup did not finish. We are looking into it; the shop itself is not affected.'),
        update(2, 'identified', -2 * DAY + 40 * 60_000, 'The storage key used by the backup had expired. A new key is in place and the backup is running again.'),
        update(3, 'resolved', -2 * DAY + 95 * 60_000, 'The backup finished and was checked. Tonight’s run will go as usual.'),
      ],
    },
    {
      id: 3,
      page_id: 1,
      kind: 'maintenance',
      title: 'Payment provider update',
      body: 'Card payments may be refused for a few minutes during the window.',
      incident_state: '',
      starts_at: at(3 * DAY),
      ends_at: at(3 * DAY + 3_600_000),
      resolved_at: null,
      author: admin,
      created_at: at(-DAY),
      updated_at: at(-DAY),
      updates: [],
    },
  ]
}

/** The demo's announcements, seeded on first use. */
export function announcementsOf(db: MockDb): MockAnnouncement[] {
  return (db.state.announcements ??= seed(db))
}

/** An announcement as the server answers it: its state and whether it is current, now. */
export function announcementView(a: MockAnnouncement, now: Date): StatusAnnouncement {
  const { incident_state, ...rest } = a
  if (a.kind === 'incident') return { ...rest, state: incident_state || 'investigating', active: incident_state !== 'resolved' }
  const t = now.getTime()
  const state = t < new Date(a.starts_at!).getTime() ? 'upcoming' : t < new Date(a.ends_at!).getTime() ? 'in_progress' : 'completed'
  return { ...rest, state, active: state !== 'completed' }
}

/** A text the public reads, checked like the server: an error, or the text. */
function cleanText(value: unknown, max: number, multiline: boolean, what: string): { text: string } | { error: string } {
  const text = String(value ?? '').replace(/\r\n/g, '\n').trim()
  if ((multiline ? TEXT_CONTROL : LINE_CONTROL).test(text)) return { error: multiline ? `${what} holds no control characters` : `${what} is one line, without control characters` }
  if ([...text].length > max) return { error: `${what} is ${max} characters at most` }
  return { text }
}

const minute = (iso: string) => {
  const d = new Date(iso)
  d.setUTCSeconds(0, 0)
  return d
}

export function announcementHandlers(db: MockDb, authed: Wrap) {
  const me = (): Actor => ({ kind: 'user', name: db.state.email || db.state.users[0]?.email || 'admin@example.com' })
  const sees = (team: number) => sessionTeams(db).some((t) => t.id === team)
  const canEdit = (team: number) => sessionTeams(db).some((t) => t.id === team && (t.role === 'editor' || t.role === 'admin'))
  const pageOf = (params: Record<string, string>) => {
    const page = db.state.statusPages.find((p) => p.id === Number(params.id))
    return page && sees(page.team_id ?? DEFAULT_TEAM) ? page : undefined
  }
  type Found = { page: NonNullable<ReturnType<typeof pageOf>>; a?: MockAnnouncement }
  /** The page of :id and the announcement of :ann, for an editor of its team. */
  const forEditor = (params: Record<string, string>): Found | Response => {
    const page = pageOf(params)
    if (!page) return error(404, 'status page not found')
    if (!canEdit(page.team_id ?? DEFAULT_TEAM)) return error(403, 'your role in this team does not allow this')
    if (params.ann === undefined) return { page }
    const a = announcementsOf(db).find((x) => x.id === Number(params.ann) && x.page_id === page.id)
    if (!a) return error(404, 'announcement not found')
    return { page, a }
  }
  /** Sets the title, and a maintenance's text and window, as the server does. */
  const apply = (body: StatusAnnouncementInput, a: MockAnnouncement, now: Date): string => {
    if (body.title !== undefined) {
      const title = cleanText(body.title, ANNOUNCEMENT_TITLE_MAX, false, 'title')
      if ('error' in title) return title.error
      if (!title.text) return 'title is required'
      a.title = title.text
    }
    if (a.kind === 'incident') return body.starts_at || body.ends_at ? 'an incident has no window: starts_at and ends_at are for a maintenance' : ''
    if (body.body !== undefined) {
      const text = cleanText(body.body, ANNOUNCEMENT_TEXT_MAX, true, 'body')
      if ('error' in text) return text.error
      a.body = text.text
    }
    for (const key of ['starts_at', 'ends_at'] as const) {
      const v = body[key]
      if (v === undefined) continue
      const d = minute(String(v))
      if (Number.isNaN(d.getTime())) return `${key} must be a time`
      a[key] = d.toISOString()
    }
    if (!a.starts_at || !a.ends_at) return 'a maintenance needs starts_at and ends_at'
    const span = new Date(a.ends_at).getTime() - new Date(a.starts_at).getTime()
    if (span <= 0 || span > MAINTENANCE_MAX_DAYS * DAY) return 'ends_at must come after starts_at, at most 31 days later'
    if (body.starts_at !== undefined && Math.abs(new Date(a.starts_at).getTime() - now.getTime()) > 365 * DAY) return 'starts_at must be within a year of now'
    return ''
  }
  const nextId = (list: { id: number }[]) => Math.max(0, ...list.map((x) => x.id)) + 1

  return [
    http.get(
      '/api/status-pages/:id/announcements',
      authed(({ params }) => {
        const page = pageOf(params)
        if (!page) return error(404, 'status page not found')
        const now = db.now()
        const list = announcementsOf(db)
          .filter((a) => a.page_id === page.id)
          .sort((a, b) => b.created_at.localeCompare(a.created_at) || b.id - a.id)
        return HttpResponse.json(list.map((a) => announcementView(a, now)))
      }),
    ),
    http.post(
      '/api/status-pages/:id/announcements',
      authed(async ({ params, request }) => {
        const found = forEditor(params)
        if (found instanceof Response) return found
        const body = (await request.json().catch(() => null)) as StatusAnnouncementInput | null
        if (!body || typeof body !== 'object') return error(400, 'invalid JSON body')
        if (body.title === undefined) return error(400, 'title is required')
        const now = db.now()
        const list = announcementsOf(db)
        const at = minute(now.toISOString()).toISOString()
        const a: MockAnnouncement = {
          id: nextId(list),
          page_id: found.page.id,
          kind: body.kind as MockAnnouncement['kind'],
          title: '',
          body: '',
          incident_state: '',
          starts_at: null,
          ends_at: null,
          resolved_at: null,
          author: me(),
          created_at: at,
          updated_at: at,
          updates: [],
        }
        if (body.kind === 'incident') {
          const state = body.state ?? 'investigating'
          if (!STATES.includes(state)) return error(400, 'state must be investigating, identified, monitoring or resolved')
          const text = cleanText(body.body, ANNOUNCEMENT_TEXT_MAX, true, 'body')
          if ('error' in text) return error(400, text.error)
          if (!text.text) return error(400, 'body is required: what the public should know')
          a.incident_state = state
          a.resolved_at = state === 'resolved' ? at : null
          a.updates = [{ id: 1, state, body: text.text, author: me(), created_at: at }]
        } else if (body.kind === 'maintenance') {
          if (body.state) return error(400, 'a maintenance has no state: it follows its window')
        } else {
          return error(400, 'kind must be incident or maintenance')
        }
        const problem = apply(body, a, now)
        if (problem) return error(400, problem)
        // Those over for more than a year go first.
        const cutoff = now.getTime() - 365 * DAY
        db.state.announcements = list.filter((x) => {
          const over = x.resolved_at ?? x.ends_at
          return x.page_id !== found.page.id || !over || new Date(over).getTime() >= cutoff
        })
        if (db.state.announcements.filter((x) => x.page_id === found.page.id).length >= PER_PAGE_MAX)
          return error(409, 'this page has 200 announcements: delete old ones first')
        db.state.announcements.push(a)
        db.record('status_announcement.create', 'status_page', found.page.id, found.page.title, `${a.kind} ${a.id}: “${a.title}”`)
        return HttpResponse.json(announcementView(a, now), { status: 201 })
      }),
    ),
    http.patch(
      '/api/status-pages/:id/announcements/:ann',
      authed(async ({ params, request }) => {
        const found = forEditor(params)
        if (found instanceof Response) return found
        const a = found.a!
        const body = (await request.json().catch(() => null)) as StatusAnnouncementInput | null
        if (!body || typeof body !== 'object') return error(400, 'invalid JSON body')
        if ((body.kind && body.kind !== a.kind) || body.state) return error(400, 'kind and state do not change: post an update to an incident')
        if (a.kind === 'incident' && body.body !== undefined) return error(400, 'an incident’s text is in its updates')
        if (body.title === undefined && body.body === undefined && !body.starts_at && !body.ends_at) return error(400, 'title, body, starts_at or ends_at is required')
        const now = db.now()
        const draft = { ...a }
        const problem = apply(body, draft, now)
        if (problem) return error(400, problem)
        Object.assign(a, draft, { updated_at: minute(now.toISOString()).toISOString() })
        db.record('status_announcement.edit', 'status_page', found.page.id, found.page.title, `${a.kind} ${a.id}: “${a.title}”`)
        return HttpResponse.json(announcementView(a, now))
      }),
    ),
    http.delete(
      '/api/status-pages/:id/announcements/:ann',
      authed(({ params }) => {
        const found = forEditor(params)
        if (found instanceof Response) return found
        const a = found.a!
        db.state.announcements = announcementsOf(db).filter((x) => x !== a)
        db.record('status_announcement.delete', 'status_page', found.page.id, found.page.title, `${a.kind} ${a.id}: “${a.title}”`)
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/status-pages/:id/announcements/:ann/updates',
      authed(async ({ params, request }) => {
        const found = forEditor(params)
        if (found instanceof Response) return found
        const a = found.a!
        if (a.kind !== 'incident') return error(409, 'only an incident gets updates: edit the maintenance instead')
        const body = (await request.json().catch(() => null)) as AnnouncementUpdateInput | null
        if (!body || typeof body !== 'object') return error(400, 'invalid JSON body')
        if (!STATES.includes(body.state)) return error(400, 'state must be investigating, identified, monitoring or resolved')
        const text = cleanText(body.body, ANNOUNCEMENT_TEXT_MAX, true, 'body')
        if ('error' in text) return error(400, text.error)
        if (!text.text) return error(400, 'body is required: what the public should know')
        if (a.updates.length >= UPDATES_MAX) return error(409, 'an incident has 50 updates at most')
        const now = db.now()
        const at = minute(now.toISOString()).toISOString()
        a.updates.push({ id: nextId(a.updates), state: body.state, body: text.text, author: me(), created_at: at })
        a.incident_state = body.state
        a.resolved_at = body.state === 'resolved' ? (a.resolved_at ?? at) : null
        a.updated_at = at
        db.record('status_announcement.post_update', 'status_page', found.page.id, found.page.title, `incident ${a.id}: “${a.title}”, state: ${body.state}`)
        return HttpResponse.json(announcementView(a, now), { status: 201 })
      }),
    ),
  ]
}
