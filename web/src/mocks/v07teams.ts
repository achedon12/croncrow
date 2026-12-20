// Teams, per-team roles, job and tag owners (0.7.0, docs/teams.md). The
// demo has two teams; the signed-in "viewer" preset is a member who views
// the Default team.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Owner, SessionTeam, TagOwner, Team, TeamMember, TeamRole } from '../lib/types'
import type { MockDb, MockState } from './db'
import { isValidTag } from '../lib/filters'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

export const DEFAULT_TEAM = 1

export interface MockTeam {
  id: number
  name: string
  created_at: string
  /** Four-eyes approval (1.0, mocks/v10approvals.ts). */
  require_approval?: boolean
  approval_ttl_minutes?: number
}

export interface MockMembership {
  team_id: number
  user_id: number
  role: TeamRole
  since: string
}

export function initialTeams(now: Date): { teams: MockTeam[]; memberships: MockMembership[] } {
  const ago = (days: number) => new Date(now.getTime() - days * 86_400_000).toISOString()
  return {
    teams: [
      { id: DEFAULT_TEAM, name: 'Default', created_at: ago(40) },
      { id: 2, name: 'Data', created_at: ago(6), require_approval: true, approval_ttl_minutes: 60 },
    ],
    memberships: [
      { team_id: DEFAULT_TEAM, user_id: 3, role: 'editor', since: ago(9) },
      { team_id: 2, user_id: 3, role: 'admin', since: ago(6) },
      { team_id: DEFAULT_TEAM, user_id: 4, role: 'viewer', since: ago(1) },
    ],
  }
}

const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }

/** The signed-in account's teams, as GET /api/session gives them. */
export function sessionTeams(db: MockDb): SessionTeam[] {
  const teams = db.state.teams ?? []
  if (db.state.role === 'admin') return teams.map((t) => ({ id: t.id, name: t.name, role: 'admin' }))
  return teams.filter((t) => t.id === DEFAULT_TEAM).map((t) => ({ id: t.id, name: t.name, role: 'viewer' }))
}

/** The signed-in account's role in a team ('' when it isn't a member). */
function roleIn(db: MockDb, team: number): TeamRole | '' {
  return sessionTeams(db).find((t) => t.id === team)?.role ?? ''
}

function allowed(db: MockDb, team: number, need: TeamRole) {
  const role = roleIn(db, team)
  return role !== '' && RANK[role] >= RANK[need]
}

/** An account's memberships, as GET /api/users lists them. */
export function userTeams(state: MockState, userId: number): TeamMember[] {
  return (state.memberships ?? [])
    .filter((m) => m.user_id === userId)
    .map((m) => ({ ...m, email: state.users.find((u) => u.id === userId)?.email ?? '', team_name: state.teams.find((t) => t.id === m.team_id)?.name ?? '' }))
}

/** Sets an account's memberships, from POST or PATCH /api/users ("" when valid). */
export function setUserTeams(state: MockState, userId: number, teams: unknown, now: Date): string {
  if (!Array.isArray(teams)) return 'teams must be a list'
  const seen = new Set<number>()
  for (const m of teams as { team_id?: number; role?: string }[]) {
    if (!state.teams.some((t) => t.id === m.team_id)) return 'unknown team'
    if (m.role !== 'viewer' && m.role !== 'editor' && m.role !== 'admin') return 'a team role is admin, editor or viewer'
    if (seen.has(m.team_id!)) return 'a team appears twice'
    seen.add(m.team_id!)
  }
  state.memberships = [
    ...state.memberships.filter((m) => m.user_id !== userId),
    ...(teams as { team_id: number; role: TeamRole }[]).map((m) => ({ team_id: m.team_id, user_id: userId, role: m.role, since: now.toISOString() })),
  ]
  return ''
}

/** A job's owner: its own, else the first of its tags that has one. */
export function ownerOf(state: MockState, own: Owner | null | undefined, tags: string[]): Owner | undefined {
  const named = (o: Owner): Owner => ({
    ...o,
    ...(o.user_id ? { email: state.users.find((u) => u.id === o.user_id)?.email ?? '' } : {}),
    ...(o.team_id ? { team_name: state.teams.find((t) => t.id === o.team_id)?.name ?? '' } : {}),
  })
  if (own && (own.user_id || own.team_id)) return named({ user_id: own.user_id ?? null, team_id: own.team_id ?? null })
  const tagged = (state.tagOwners ?? []).filter((o) => tags.includes(o.tag)).sort((a, b) => a.tag.localeCompare(b.tag))[0]
  return tagged ? named({ user_id: tagged.user_id, team_id: tagged.team_id, tag: tagged.tag }) : undefined
}

export function teamHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const teamOf = (params: Record<string, string>) => db.state.teams.find((t) => t.id === Number(params.id))
  const view = (t: MockTeam): Team => {
    const jobs = db.jobs().filter((j) => (j.team_id ?? DEFAULT_TEAM) === t.id)
    const hosts = db.hosts().filter((h) => (h.team_id ?? DEFAULT_TEAM) === t.id)
    return {
      ...t,
      members: db.state.memberships.filter((m) => m.team_id === t.id).length,
      hosts: hosts.length,
      jobs: jobs.length,
      my_role: roleIn(db, t.id) || 'viewer',
      require_approval: Boolean(t.require_approval),
      approval_ttl_minutes: t.approval_ttl_minutes ?? 60,
    }
  }
  const members = (team: number): TeamMember[] =>
    db.state.memberships
      .filter((m) => m.team_id === team)
      .map((m) => ({ ...m, email: db.state.users.find((u) => u.id === m.user_id)?.email ?? '', team_name: db.state.teams.find((t) => t.id === team)?.name ?? '' }))
      .sort((a, b) => a.email.localeCompare(b.email))
  const validName = (name: unknown) => (typeof name === 'string' && name.trim() && name.trim().length <= 60 ? name.trim() : '')

  return [
    http.get(
      '/api/teams',
      authed(() => HttpResponse.json(db.state.teams.filter((t) => roleIn(db, t.id) !== '').map(view))),
    ),
    http.post(
      '/api/teams',
      adminOnly(async ({ request }) => {
        const name = validName(((await request.json()) as { name?: unknown }).name)
        if (!name) return error(400, 'a team name has 1 to 60 characters')
        if (db.state.teams.some((t) => t.name.toLowerCase() === name.toLowerCase())) return error(409, 'a team with this name already exists')
        const team = { id: db.state.nextId++, name, created_at: db.now().toISOString() }
        db.state.teams.push(team)
        db.record('team.create', 'team', team.id, name)
        db.save()
        return HttpResponse.json(view(team), { status: 201 })
      }),
    ),
    http.patch(
      '/api/teams/:id',
      authed(async ({ params, request }) => {
        const team = teamOf(params)
        if (!team || roleIn(db, team.id) === '') return error(404, 'not found')
        if (!allowed(db, team.id, 'admin')) return error(403, 'only the admins of the team rename it')
        const body = (await request.json()) as { name?: unknown; require_approval?: unknown; approval_ttl_minutes?: unknown }
        const approval = body.require_approval !== undefined || body.approval_ttl_minutes !== undefined
        if (body.name !== undefined || !approval) {
          const name = validName(body.name)
          if (!name) return error(400, 'a team name has 1 to 60 characters')
          if (db.state.teams.some((t) => t.id !== team.id && t.name.toLowerCase() === name.toLowerCase())) return error(409, 'a team with this name already exists')
          team.name = name
          db.record('team.rename', 'team', team.id, name)
        }
        if (approval) {
          const ttl = body.approval_ttl_minutes === undefined ? (team.approval_ttl_minutes ?? 60) : Number(body.approval_ttl_minutes)
          if (!Number.isInteger(ttl) || ttl < 5 || ttl > 1440) return error(400, 'approval_ttl_minutes must be from 5 to 1440')
          team.require_approval = body.require_approval === undefined ? Boolean(team.require_approval) : Boolean(body.require_approval)
          team.approval_ttl_minutes = ttl
          db.record('team.approval', 'team', team.id, team.name, `four-eyes approval: ${team.require_approval ? 'on' : 'off'}, requests expire after ${ttl} minutes`)
        }
        db.save()
        return HttpResponse.json(view(team))
      }),
    ),
    http.delete(
      '/api/teams/:id',
      adminOnly(({ params }) => {
        const team = teamOf(params)
        if (!team) return error(404, 'not found')
        if (team.id === DEFAULT_TEAM) return error(409, 'the Default team stays')
        const v = view(team)
        if (v.hosts || v.jobs) return error(409, 'the team still has hosts or jobs: move them first')
        db.state.teams = db.state.teams.filter((t) => t.id !== team.id)
        db.state.memberships = db.state.memberships.filter((m) => m.team_id !== team.id)
        db.state.retentionRules = db.state.retentionRules.filter((r) => r.team_id !== team.id)
        db.record('team.delete', 'team', team.id, team.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.get(
      '/api/teams/:id/members',
      authed(({ params }) => {
        const team = teamOf(params)
        if (!team || roleIn(db, team.id) === '') return error(404, 'not found')
        return HttpResponse.json(members(team.id))
      }),
    ),
    http.put(
      '/api/teams/:id/members',
      authed(async ({ params, request }) => {
        const team = teamOf(params)
        if (!team || roleIn(db, team.id) === '') return error(404, 'not found')
        if (!allowed(db, team.id, 'admin')) return error(403, 'only the admins of the team manage its members')
        const body = (await request.json()) as { email?: string; role?: string }
        if (body.role !== 'viewer' && body.role !== 'editor' && body.role !== 'admin') return error(400, 'role must be admin, editor or viewer')
        const user = db.state.users.find((u) => u.email.toLowerCase() === (body.email ?? '').trim().toLowerCase())
        if (!user) return error(404, 'no account with this email')
        if (user.role === 'admin') return error(409, 'a server admin is in every team already')
        const existing = db.state.memberships.find((m) => m.team_id === team.id && m.user_id === user.id)
        if (existing) existing.role = body.role
        else db.state.memberships.push({ team_id: team.id, user_id: user.id, role: body.role, since: db.now().toISOString() })
        db.record('team.member_set', 'team', team.id, `${user.email} ${body.role} in ${team.name}`)
        db.save()
        return HttpResponse.json(members(team.id).find((m) => m.user_id === user.id))
      }),
    ),
    http.delete(
      '/api/teams/:id/members/:user',
      authed(({ params }) => {
        const team = teamOf(params)
        if (!team || roleIn(db, team.id) === '') return error(404, 'not found')
        if (!allowed(db, team.id, 'admin')) return error(403, 'only the admins of the team manage its members')
        const user = Number(params.user)
        if (!db.state.memberships.some((m) => m.team_id === team.id && m.user_id === user)) return error(404, 'not a member')
        db.state.memberships = db.state.memberships.filter((m) => !(m.team_id === team.id && m.user_id === user))
        db.record('team.member_remove', 'team', team.id, team.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.get(
      '/api/tag-owners',
      authed(() => {
        const visible = (o: TagOwner) => db.state.role === 'admin' || (o.team_id != null && roleIn(db, o.team_id) !== '') || o.user_id === db.state.users[0]?.id
        return HttpResponse.json((db.state.tagOwners ?? []).filter(visible).map((o) => ({ ...o, ...ownerOf(db.state, o, []), tag: o.tag })))
      }),
    ),
    http.put(
      '/api/tag-owners/:tag',
      adminOnly(async ({ params, request }) => {
        const tag = String(params.tag)
        if (!isValidTag(tag)) return error(400, 'invalid tag')
        const owner = (await request.json()) as { user_id?: number | null; team_id?: number | null } | null
        db.state.tagOwners = (db.state.tagOwners ?? []).filter((o) => o.tag !== tag)
        if (owner && (owner.user_id || owner.team_id)) {
          if (owner.user_id && !db.state.users.some((u) => u.id === owner.user_id)) return error(400, 'unknown account')
          if (owner.team_id && !db.state.teams.some((t) => t.id === owner.team_id)) return error(400, 'unknown team')
          db.state.tagOwners.push({ tag, user_id: owner.user_id ?? null, team_id: owner.team_id ?? null, created_at: db.now().toISOString() })
        }
        db.record('tag_owner.set', 'tag', null, tag)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
