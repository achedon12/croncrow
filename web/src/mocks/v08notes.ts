// Notes on runs and incidents (0.8.0, docs/incidents.md#notes): Markdown
// written by people, changed or deleted by their author or an admin. The
// fixtures' incident notes (timeline events until 0.7) become notes, like
// the server's upgrade does.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Incident, Note, NoteTarget } from '../lib/types'
import { NOTE_MAX } from '../lib/limits'
import type { MockDb } from './db'
import { withRunbookFlags } from './v07runbooks'
import { incidentTickets } from './v09tickets'
import { postmortemIdOf } from './v10postmortems'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** A note as kept in the demo's state. */
export type MockNote = Omit<Note, 'mine' | 'can_edit' | 'can_delete'>

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

/** The notes of the demo, the fixtures' incident notes first. */
export function notesOf(db: MockDb): MockNote[] {
  if (!db.state.notes) {
    let next = 1
    db.state.notes = db.incidents().flatMap((incident) =>
      (incident.events ?? [])
        .filter((e) => e.kind === 'note')
        .map((e) => ({ id: next++, run_id: null, incident_id: incident.id, author: e.actor, body: e.text, created_at: e.at, updated_at: null })),
    )
  }
  return db.state.notes
}

/** Checks a note's text: 1 to NOTE_MAX characters. */
function cleanBody(body: { body?: string; text?: string }): string | null {
  const text = (body.body ?? body.text ?? '').trim()
  return text && [...text].length <= NOTE_MAX ? text : null
}

export function v08NoteHandlers(db: MockDb, authed: Wrap) {
  const view = (n: MockNote): Note => {
    const mine = n.author?.kind === 'user' && n.author.name === db.state.email
    const admin = db.state.role === 'admin'
    return { ...n, mine, can_edit: mine || admin, can_delete: mine || admin }
  }
  const list = (target: NoteTarget, id: number) =>
    notesOf(db)
      .filter((n) => (target === 'run' ? n.run_id === id : n.incident_id === id))
      .map(view)
  const add = (target: NoteTarget, id: number, body: string): MockNote => {
    const notes = notesOf(db)
    const note: MockNote = {
      id: Math.max(0, ...notes.map((n) => n.id)) + 1,
      run_id: target === 'run' ? id : null,
      incident_id: target === 'incident' ? id : null,
      author: { kind: 'user', name: db.state.email },
      body,
      created_at: db.now().toISOString(),
      updated_at: null,
    }
    notes.push(note)
    db.record('note.create', 'note', note.id, `${target} ${id}`, `on ${target} ${id}, ${[...body].length} characters`)
    db.save()
    return note
  }
  // The incident's detail: its notes, out of its timeline.
  const incidentView = (incident: Incident) => ({
    ...withRunbookFlags(db, [incident])[0],
    events: (incident.events ?? []).filter((e) => e.kind !== 'note').slice(-200),
    notes: list('incident', incident.id),
    tickets: incidentTickets(db, incident),
    postmortem_id: postmortemIdOf(db, incident.id),
  })
  const runExists = (id: number) => db.jobs().some((j) => db.runsOf(j.id).some((r) => r.id === id))

  return [
    http.get(
      '/api/incidents/:id',
      authed(({ params }) => {
        const incident = db.incident(Number(params.id))
        if (!incident) return error(404, 'incident not found')
        return HttpResponse.json(incidentView(incident))
      }),
    ),
    http.get(
      '/api/incidents/:id/notes',
      authed(({ params }) => {
        const incident = db.incident(Number(params.id))
        if (!incident) return error(404, 'incident not found')
        return HttpResponse.json({ items: list('incident', incident.id) })
      }),
    ),
    http.post(
      '/api/incidents/:id/notes',
      authed(async ({ params, request }) => {
        const incident = db.incident(Number(params.id))
        if (!incident) return error(404, 'incident not found')
        const body = cleanBody((await request.json()) as { body?: string; text?: string })
        if (body === null) return error(400, `a note is 1 to ${NOTE_MAX} characters`)
        add('incident', incident.id, body)
        return HttpResponse.json(incidentView(db.incident(incident.id)!))
      }),
    ),
    http.get(
      '/api/runs/:id/notes',
      authed(({ params }) => {
        const id = Number(params.id)
        if (!runExists(id)) return error(404, 'run not found')
        return HttpResponse.json({ items: list('run', id) })
      }),
    ),
    http.post(
      '/api/runs/:id/notes',
      authed(async ({ params, request }) => {
        const id = Number(params.id)
        if (!runExists(id)) return error(404, 'run not found')
        const body = cleanBody((await request.json()) as { body?: string })
        if (body === null) return error(400, `a note is 1 to ${NOTE_MAX} characters`)
        return HttpResponse.json(view(add('run', id, body)), { status: 201 })
      }),
    ),
    http.patch(
      '/api/notes/:id',
      authed(async ({ params, request }) => {
        const note = notesOf(db).find((n) => n.id === Number(params.id))
        if (!note) return error(404, 'note not found')
        if (!view(note).can_edit) return error(403, 'only its author or a server administrator can change a note')
        const body = cleanBody((await request.json()) as { body?: string })
        if (body === null) return error(400, `a note is 1 to ${NOTE_MAX} characters`)
        note.body = body
        note.updated_at = db.now().toISOString()
        db.record('note.update', 'note', note.id, note.run_id ? `run ${note.run_id}` : `incident ${note.incident_id}`)
        db.save()
        return HttpResponse.json(view(note))
      }),
    ),
    http.delete(
      '/api/notes/:id',
      authed(({ params }) => {
        const note = notesOf(db).find((n) => n.id === Number(params.id))
        if (!note) return error(404, 'note not found')
        if (!view(note).can_delete) return error(403, 'only its author or an administrator can delete a note')
        db.state.notes = notesOf(db).filter((n) => n.id !== note.id)
        db.record('note.delete', 'note', note.id, note.run_id ? `run ${note.run_id}` : `incident ${note.incident_id}`)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
