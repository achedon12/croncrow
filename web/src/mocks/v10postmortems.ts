// Post-mortems (1.0.0, docs/incidents.md#post-mortems): one per resolved
// incident, started from the facts of the incident, with follow-up
// actions, like the server does. The demo has one, published, on the
// latest resolved incident of the Default team.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Actor, Incident, Postmortem, PostmortemAction, PostmortemActionInput, PostmortemStatus, PostmortemSummary } from '../lib/types'
import { POSTMORTEM_ACTION_MAX, POSTMORTEM_ACTIONS_MAX, POSTMORTEM_MAX_BYTES } from '../lib/limits'
import type { MockDb } from './db'
import { DEFAULT_TEAM, sessionTeams } from './v07teams'
import { jobHasRunbook } from './v07runbooks'
import { notesOf } from './v08notes'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** A post-mortem as kept in the demo's state: what the server stores. */
export interface MockPostmortem {
  id: number
  incident_id: number
  status: PostmortemStatus
  body: string
  author: Actor | null
  created_at: string
  updated_by: Actor | null
  updated_at: string
  published_at: string | null
  actions: (Omit<PostmortemAction, 'owner'> & { owner_id: number | null })[]
}

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
const bytes = (text: string) => new TextEncoder().encode(text).length
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/
// eslint-disable-next-line no-control-regex
const LINE_CONTROL = /[\u0000-\u001f\u007f]/
const DATE = /^\d{4}-\d{2}-\d{2}$/

const pad = (n: number) => String(n).padStart(2, '0')
/** How times are written in a post-mortem, as the server does. */
function mdTime(iso: string): string {
  const d = new Date(iso)
  return `${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())} UTC`
}
function mdDuration(ms: number): string {
  if (ms < 60_000) return `${Math.floor(ms / 1000)} s`
  const days = Math.floor(ms / 86_400_000)
  const hours = Math.floor((ms % 86_400_000) / 3_600_000)
  const mins = Math.floor((ms % 3_600_000) / 60_000)
  return [days ? `${days} d` : '', hours ? `${hours} h` : '', mins && !days ? `${mins} min` : ''].filter(Boolean).join(' ')
}
const mdEscape = (v: string) => v.replace(/[\r\n\t]/g, ' ').replace(/[\\`*_[\]<>|#~!]/g, (c) => `\\${c}`)
const mdActor = (a: Actor | null) => (a ? (a.kind === 'link' ? `the link sent to ${mdEscape(a.name)}` : mdEscape(a.name)) : '')

const EVENT_TEXT: Record<string, string> = {
  opened: 'Opened',
  failure: 'Failed again',
  missed: 'Missed a run',
  acknowledged: 'Acknowledged',
  escalated: 'Escalated',
  resolved: 'Resolved',
  recovered: 'Recovered: the job ran fine again',
  note: 'Note',
}

/** The facts a post-mortem of an incident starts with (internal/api/postmortems.go). */
export function postmortemTemplate(db: MockDb, incident: Incident): string {
  const jobUrl = `${window.location.origin}/jobs/${incident.job_id}`
  const lines: string[] = [`# Post-mortem: ${mdEscape(incident.title)}`, '', `- **Job:** [${mdEscape(incident.job_label)}](${jobUrl})`]
  if (!incident.push && incident.hostname) lines.push(`- **Host:** ${mdEscape(incident.hostname)}`)
  const team = db.state.teams.find((t) => t.id === teamOf(db, incident))
  if (team) lines.push(`- **Team:** ${mdEscape(team.name)}`)
  lines.push(`- **Opened:** ${mdTime(incident.opened_at)}`)
  if (incident.acknowledged_at) lines.push(`- **Acknowledged:** ${mdTime(incident.acknowledged_at)}${incident.acknowledged_by ? ` by ${mdActor(incident.acknowledged_by)}` : ''}`)
  if (incident.resolved_at) {
    lines.push(`- **Resolved:** ${mdTime(incident.resolved_at)}${incident.resolved_by ? ` by ${mdActor(incident.resolved_by)}` : ', the job ran fine again'}`)
    lines.push(`- **Duration:** ${mdDuration(new Date(incident.resolved_at).getTime() - new Date(incident.opened_at).getTime())}`)
  }
  lines.push(`- **Failures:** ${incident.failures}, **missed runs:** ${incident.missed}`)
  if (jobHasRunbook(db, incident.job_id)) lines.push(`- **Runbook:** [the job's runbook](${jobUrl}#runbook)`)
  lines.push('', '## Summary', '', '_What happened, who and what it affected._', '', '## Timeline', '')
  const runIds: number[] = []
  for (const e of incident.events ?? []) {
    if (e.kind === 'note') continue
    let text = EVENT_TEXT[e.kind] ?? e.kind
    if (e.actor) text += ` by ${mdActor(e.actor)}`
    if (e.run_id) {
      text += ` ([run ${e.run_id}](${jobUrl}?run=${e.run_id}))`
      if (!runIds.includes(e.run_id) && runIds.length < 50) runIds.push(e.run_id)
    }
    lines.push(`- ${mdTime(e.at)}: ${text}`)
  }
  const runs = db.runsOf(incident.job_id).filter((r) => runIds.includes(r.id))
  if (runs.length) {
    lines.push('', '## Runs', '', '| Run | Status | Exit code | Duration | Started |', '| --- | --- | --- | --- | --- |')
    for (const run of runs) {
      const duration = run.duration_ms == null ? '–' : run.duration_ms < 60_000 ? `${(run.duration_ms / 1000).toFixed(1)} s` : mdDuration(run.duration_ms)
      lines.push(`| [${run.id}](${jobUrl}?run=${run.id}) | ${run.status} | ${run.exit_code ?? '–'} | ${duration} | ${mdTime(run.started_at)} |`)
    }
  }
  const alerts = db.alertList().filter((a) => a.incident_id === incident.id)
  if (alerts.length) {
    lines.push('', '## Alerts sent', '')
    for (const a of [...alerts].reverse()) lines.push(`- ${mdTime(a.created_at)}: ${a.kind}, ${mdEscape(a.title ?? '')}`)
  }
  const notes = notesOf(db).filter((n) => n.incident_id === incident.id || (n.run_id !== null && runIds.includes(n.run_id)))
  if (notes.length) {
    lines.push('', '## Notes')
    for (const n of notes) {
      const where = n.run_id ? `on [run ${n.run_id}](${jobUrl}?run=${n.run_id})` : 'on the incident'
      lines.push('', `**${mdActor(n.author) || 'someone'}**, ${mdTime(n.created_at)}, ${where}:`, '', ...n.body.split('\n').map((l) => `> ${l}`.trimEnd()))
    }
  }
  lines.push('', '## Root cause', '', '_Why it happened._', '', '## What went well, what did not', '', '## Lessons learned', '')
  return lines.join('\n')
}

function teamOf(db: MockDb, incident: Incident): number {
  return incident.team_id ?? db.jobs().find((j) => j.id === incident.job_id)?.team_id ?? DEFAULT_TEAM
}

/** The demo's post-mortems, the seeded one first. */
function postmortemsOf(db: MockDb): MockPostmortem[] {
  if (!db.state.postmortems) {
    const resolved = db
      .incidents()
      .filter((i) => i.status === 'resolved' && i.resolved_at && teamOf(db, i) === DEFAULT_TEAM)
      .sort((a, b) => b.resolved_at!.localeCompare(a.resolved_at!))[0]
    db.state.postmortems = []
    if (resolved) {
      const at = (min: number) => new Date(new Date(resolved.resolved_at!).getTime() + min * 60_000).toISOString()
      const facts = postmortemTemplate(db, resolved)
      const body = facts
        .replace('_What happened, who and what it affected._', `The job failed ${resolved.failures || 1} time(s) in a row; nothing downstream lost data, but the next steps ran on stale input.`)
        .replace('_Why it happened._', 'A dependency the job calls was restarted during its run, and the job does not retry.')
        .replace('## Lessons learned\n', '## Lessons learned\n\n- Retry the call once before failing.\n- Keep restarts out of the job\'s window.\n')
      const oncall: Actor = { kind: 'user', name: 'oncall@example.com' }
      db.state.postmortems.push({
        id: 1,
        incident_id: resolved.id,
        status: 'published',
        body,
        author: oncall,
        created_at: at(40),
        updated_by: oncall,
        updated_at: at(95),
        published_at: at(95),
        actions: [
          { id: 1, text: 'Retry the call once before failing', owner_id: 2, due_date: at(60 * 24 * 7).slice(0, 10), done: true, done_at: at(90), done_by: oncall, created_at: at(45) },
          { id: 2, text: 'Move the restart window out of the job’s schedule', owner_id: 3, due_date: at(60 * 24 * 14).slice(0, 10), done: false, done_at: null, done_by: null, created_at: at(46) },
          { id: 3, text: 'Add the job to the morning digest', owner_id: null, due_date: null, done: false, done_at: null, done_by: null, created_at: at(47) },
        ],
      })
    }
  }
  return db.state.postmortems
}

/** The post-mortem of an incident, for its detail. */
export function postmortemIdOf(db: MockDb, incidentId: number): number | undefined {
  return postmortemsOf(db).find((p) => p.incident_id === incidentId)?.id
}

export function postmortemHandlers(db: MockDb, authed: Wrap) {
  const isMember = (user: number, team: number) => (db.state.memberships ?? []).some((m) => m.user_id === user && m.team_id === team)
  const me = (): Actor => ({ kind: 'user', name: db.state.email || db.state.users[0]?.email || 'admin@example.com' })
  const sees = (team: number) => sessionTeams(db).some((t) => t.id === team)
  const canEdit = (team: number) => sessionTeams(db).some((t) => t.id === team && (t.role === 'editor' || t.role === 'admin'))
  const incidentOf = (p: MockPostmortem) => db.incident(p.incident_id)
  const summary = (p: MockPostmortem): PostmortemSummary | null => {
    const incident = incidentOf(p)
    if (!incident) return null
    return {
      id: p.id,
      incident_id: p.incident_id,
      incident_title: incident.title,
      job_id: incident.job_id,
      job_label: incident.job_label,
      job_type: incident.job_type,
      host_id: incident.host_id,
      hostname: incident.hostname,
      team_id: teamOf(db, incident),
      status: p.status,
      author: p.author,
      created_at: p.created_at,
      updated_by: p.updated_by,
      updated_at: p.updated_at,
      published_at: p.published_at,
      actions_total: p.actions.length,
      actions_open: p.actions.filter((a) => !a.done).length,
    }
  }
  const detail = (p: MockPostmortem): Postmortem => {
    const s = summary(p)!
    const mine = p.author?.kind === 'user' && p.author.name === me().name
    const edit = canEdit(s.team_id)
    const admin = sessionTeams(db).some((t) => t.id === s.team_id && t.role === 'admin')
    return {
      ...s,
      body: p.body,
      actions: p.actions.map(({ owner_id, ...a }) => ({
        ...a,
        // The email only while the owner is a member of the team.
        owner:
          owner_id === null
            ? null
            : {
                id: owner_id,
                email: isMember(owner_id, s.team_id) ? (db.state.users.find((u) => u.id === owner_id)?.email ?? '') : '',
              },
      })),
      mine,
      can_edit: edit,
      can_delete: admin || (mine && edit),
    }
  }
  /** The post-mortem of :id when the caller sees its team. */
  const find = (params: Record<string, string>) => {
    const p = postmortemsOf(db).find((x) => x.id === Number(params.id))
    const s = p ? summary(p) : null
    return p && s && sees(s.team_id) ? { p, s } : null
  }
  const touch = (p: MockPostmortem) => {
    p.updated_by = me()
    p.updated_at = db.now().toISOString()
  }
  /** Checks an action's fields; a message when one is wrong. */
  const applyAction = (team: number, input: PostmortemActionInput, a: MockPostmortem['actions'][number]): string => {
    if (input.text !== undefined) {
      const text = String(input.text).trim()
      if (!text || [...text].length > POSTMORTEM_ACTION_MAX) return `text is 1 to ${POSTMORTEM_ACTION_MAX} characters`
      if (LINE_CONTROL.test(text)) return 'text is one line, without control characters'
      a.text = text
    }
    if (input.owner_id !== undefined) {
      if (input.owner_id !== null) {
        // A member of the team, or the calling server administrator.
        const user = db.state.users.find((u) => u.id === input.owner_id)
        const self = user?.email === me().name && user.role === 'admin'
        if (!user || (!self && !isMember(user.id, team))) return 'owner_id must be a member of the team'
      }
      a.owner_id = input.owner_id
    }
    if (input.due_date !== undefined) {
      const due = input.due_date
      if (due && (!DATE.test(due) || Number.isNaN(Date.parse(due)) || Number(due.slice(0, 4)) < 2000 || Number(due.slice(0, 4)) > 2199))
        return 'due_date must be YYYY-MM-DD or null'
      a.due_date = due || null
    }
    if (input.done !== undefined && input.done !== a.done) {
      a.done = input.done
      a.done_at = input.done ? db.now().toISOString() : null
      a.done_by = input.done ? me() : null
    }
    return ''
  }

  return [
    http.get(
      '/api/postmortems',
      authed(({ request }) => {
        const url = new URL(request.url)
        const status = url.searchParams.get('status') ?? ''
        if (!['', 'all', 'draft', 'published'].includes(status)) return error(400, 'status must be all, draft or published')
        const open = url.searchParams.get('open_actions') ?? ''
        if (!['', 'true', 'false', '1', '0'].includes(open)) return error(400, 'open_actions must be true or false')
        const team = url.searchParams.get('team')
        if (team && !sees(Number(team))) return error(404, 'team not found')
        const page = Math.max(1, Number(url.searchParams.get('page')) || 1)
        const perPage = Math.min(200, Math.max(1, Number(url.searchParams.get('per_page')) || 50))
        const items = postmortemsOf(db)
          .map(summary)
          .filter((s): s is PostmortemSummary => s !== null && sees(s.team_id))
          .filter((s) => (status === '' || status === 'all' || s.status === status) && (!team || s.team_id === Number(team)))
          .filter((s) => !(open === 'true' || open === '1') || s.actions_open > 0)
          .sort((a, b) => b.updated_at.localeCompare(a.updated_at) || b.id - a.id)
        return HttpResponse.json({ items: items.slice((page - 1) * perPage, page * perPage), total: items.length })
      }),
    ),
    http.post(
      '/api/incidents/:id/postmortem',
      authed(({ params }) => {
        const incident = db.incident(Number(params.id))
        if (!incident || !sees(teamOf(db, incident))) return error(404, 'incident not found')
        if (!canEdit(teamOf(db, incident))) return error(403, 'your role in this team does not allow this')
        if (incident.status !== 'resolved') return error(409, 'only a resolved incident gets a post-mortem')
        const list = postmortemsOf(db)
        if (list.some((p) => p.incident_id === incident.id)) return error(409, 'this incident has a post-mortem already')
        const now = db.now().toISOString()
        const p: MockPostmortem = {
          id: Math.max(0, ...list.map((x) => x.id)) + 1,
          incident_id: incident.id,
          status: 'draft',
          body: postmortemTemplate(db, incident),
          author: me(),
          created_at: now,
          updated_by: me(),
          updated_at: now,
          published_at: null,
          actions: [],
        }
        list.push(p)
        db.record('postmortem.create', 'postmortem', p.id, incident.title, `of incident ${incident.id}`)
        db.save()
        return HttpResponse.json(detail(p), { status: 201 })
      }),
    ),
    http.get(
      '/api/postmortems/:id',
      authed(({ params }) => {
        const found = find(params)
        return found ? HttpResponse.json(detail(found.p)) : error(404, 'post-mortem not found')
      }),
    ),
    http.get(
      '/api/postmortems/:id/template',
      authed(({ params }) => {
        const found = find(params)
        const incident = found ? incidentOf(found.p) : null
        return found && incident ? HttpResponse.json({ body: postmortemTemplate(db, incident) }) : error(404, 'post-mortem not found')
      }),
    ),
    http.get(
      '/api/postmortems/:id/export',
      authed(({ params }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        const { p } = found
        const actions = detail(p).actions.map((a) => {
          const extra = [
            a.owner?.email ? `owner: ${mdEscape(a.owner.email)}` : '',
            a.due_date ? `due ${a.due_date}` : '',
            a.done_at ? `done ${a.done_at.slice(0, 10)}${a.done_by ? ` by ${mdActor(a.done_by)}` : ''}` : '',
          ].filter(Boolean)
          return `- [${a.done ? 'x' : ' '}] ${mdEscape(a.text)}${extra.length ? ` (${extra.join(', ')})` : ''}`
        })
        const text = [
          p.body.replace(/\n+$/, ''),
          '',
          '## Follow-up actions',
          '',
          ...(actions.length ? actions : ['None.']),
          '',
          '---',
          '',
          `${p.status === 'published' ? 'Published' : 'Draft'}, last changed ${mdTime(p.updated_at)}${p.updated_by ? ` by ${mdActor(p.updated_by)}` : ''}.`,
          '',
        ].join('\n')
        return new HttpResponse(text, {
          headers: { 'Content-Type': 'text/markdown; charset=utf-8', 'Content-Disposition': `attachment; filename="croncrow-postmortem-${p.incident_id}.md"` },
        })
      }),
    ),
    http.patch(
      '/api/postmortems/:id',
      authed(async ({ params, request }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        if (!canEdit(found.s.team_id)) return error(403, 'your role in this team does not allow this')
        const body = (await request.json().catch(() => null)) as { body?: string; status?: string } | null
        if (!body || (body.body === undefined && body.status === undefined)) return error(400, 'body or status is required')
        const { p } = found
        const details: string[] = []
        if (body.body !== undefined) {
          const text = String(body.body).replace(/\r\n/g, '\n').replace(CONTROL, '').trim()
          if (!text) return error(400, 'text is required')
          if (bytes(text) > POSTMORTEM_MAX_BYTES) return error(400, 'a post-mortem is 100 KB at most')
          p.body = text
          details.push(`text: ${[...text].length} characters`)
        }
        if (body.status !== undefined) {
          if (body.status !== 'draft' && body.status !== 'published') return error(400, 'status must be draft or published')
          if (body.status !== p.status) {
            details.push(`status: ${body.status}`)
            p.published_at = body.status === 'published' ? db.now().toISOString() : null
          }
          p.status = body.status
        }
        touch(p)
        db.record('postmortem.update', 'postmortem', p.id, found.s.incident_title, details.join('; '))
        db.save()
        return HttpResponse.json(detail(p))
      }),
    ),
    http.delete(
      '/api/postmortems/:id',
      authed(({ params }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        if (!detail(found.p).can_delete) return error(403, 'only its author or an administrator of the team can delete a post-mortem')
        db.state.postmortems = postmortemsOf(db).filter((p) => p.id !== found.p.id)
        db.record('postmortem.delete', 'postmortem', found.p.id, found.s.incident_title)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/postmortems/:id/actions',
      authed(async ({ params, request }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        if (!canEdit(found.s.team_id)) return error(403, 'your role in this team does not allow this')
        const input = (await request.json().catch(() => null)) as PostmortemActionInput | null
        if (!input || input.text === undefined) return error(400, 'text is required')
        const { p } = found
        if (p.actions.length >= POSTMORTEM_ACTIONS_MAX) return error(409, `this post-mortem has ${POSTMORTEM_ACTIONS_MAX} actions, the most it can have`)
        const action: MockPostmortem['actions'][number] = {
          id: Math.max(0, ...postmortemsOf(db).flatMap((x) => x.actions.map((a) => a.id))) + 1,
          text: '',
          owner_id: null,
          due_date: null,
          done: false,
          done_at: null,
          done_by: null,
          created_at: db.now().toISOString(),
        }
        const problem = applyAction(found.s.team_id, input, action)
        if (problem) return error(400, problem)
        p.actions.push(action)
        touch(p)
        db.record('postmortem.action_add', 'postmortem', p.id, found.s.incident_title, `action ${action.id} added`)
        db.save()
        return HttpResponse.json(detail(p), { status: 201 })
      }),
    ),
    http.patch(
      '/api/postmortems/:id/actions/:action',
      authed(async ({ params, request }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        if (!canEdit(found.s.team_id)) return error(403, 'your role in this team does not allow this')
        const action = found.p.actions.find((a) => a.id === Number(params.action))
        if (!action) return error(404, 'action not found')
        const input = (await request.json().catch(() => null)) as PostmortemActionInput | null
        if (!input) return error(400, 'invalid JSON body')
        const copy = { ...action }
        const problem = applyAction(found.s.team_id, input, copy)
        if (problem) return error(400, problem)
        Object.assign(action, copy)
        touch(found.p)
        db.record('postmortem.action_update', 'postmortem', found.p.id, found.s.incident_title, `action ${action.id} changed`)
        db.save()
        return HttpResponse.json(detail(found.p))
      }),
    ),
    http.delete(
      '/api/postmortems/:id/actions/:action',
      authed(({ params }) => {
        const found = find(params)
        if (!found) return error(404, 'post-mortem not found')
        if (!canEdit(found.s.team_id)) return error(403, 'your role in this team does not allow this')
        const index = found.p.actions.findIndex((a) => a.id === Number(params.action))
        if (index < 0) return error(404, 'action not found')
        const [action] = found.p.actions.splice(index, 1)
        touch(found.p)
        db.record('postmortem.action_delete', 'postmortem', found.p.id, found.s.incident_title, `action ${action!.id} deleted`)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
