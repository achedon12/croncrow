// SCIM provisioning (1.0.0, docs/scim.md): the settings of Settings →
// Provisioning, like the server keeps them. The identity provider's own
// routes (/scim/v2) are not part of the demo: its state is seeded.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { ScimMapping, ScimProvisionedGroup, ScimProvisionedUser, ScimStatus, ScimToken, TeamRole } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const PREFIX = 'ccscim_'
const TOKENS_MAX = 5
const NAME_MAX = 100
const GROUP_MAX = 256
const MAPPINGS_MAX = 100
const ROLES: TeamRole[] = ['viewer', 'editor', 'admin']
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/

interface MockScimGroup {
  id: number
  display_name: string
  external_id: string
  members: number[]
}

/** The demo's SCIM state. */
export interface MockScim {
  tokens: ScimToken[]
  mappings: { group: string; team_id: number; role: TeamRole }[]
  admin_group: string
  /** Provisioned accounts, by id, with what the identity provider said of them. */
  users: { id: number; user_name: string; external_id: string; display_name: string; created: boolean }[]
  groups: MockScimGroup[]
}

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function sampleToken(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(24))
  return PREFIX + btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function seed(db: MockDb): MockScim {
  const ago = (days: number) => new Date(db.now().getTime() - days * 86_400_000).toISOString()
  const team = db.state.teams[0]?.id ?? 1
  return {
    tokens: [{ id: 1, name: 'Entra ID', prefix: 'ccscim_Q2xh', created_at: ago(6), last_used_at: ago(0.02), created_by: db.state.users[0]?.email ?? '' }],
    mappings: [{ group: 'Croncrow Platform', team_id: team, role: 'editor' }],
    admin_group: '',
    users: [{ id: 3, user_name: 'dev-team@example.com', external_id: '6f3d3c7e-5a6b-4f1e-9d47-0b1d7c2c9a11', display_name: 'Dev Team', created: false }],
    groups: [{ id: 1, display_name: 'Croncrow Platform', external_id: '8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159', members: [3] }],
  }
}

/** The demo's SCIM state, seeded on first use. */
export function scimState(db: MockDb): MockScim {
  return (db.state.scim ??= seed(db))
}

/** Whether SCIM manages an account (shown on Settings → Users). */
export function scimManaged(db: MockDb, id: number): boolean {
  return scimState(db).users.some((u) => u.id === id)
}

const matches = (g: MockScimGroup, name: string) =>
  name !== '' && (g.display_name.toLowerCase() === name.toLowerCase() || g.external_id === name || String(g.id) === name)

export function scimHandlers(db: MockDb, adminOnly: Wrap) {
  const teamName = (id: number) => db.state.teams.find((t) => t.id === id)?.name ?? ''
  const status = (): ScimStatus => {
    const s = scimState(db)
    return {
      enabled: true,
      active: s.tokens.length > 0,
      base_url: `${location.origin}/scim/v2`,
      env_token: false,
      admin_group: s.admin_group,
      admin_group_from_env: false,
      mappings: s.mappings.map((m) => ({ ...m, team_name: teamName(m.team_id) })),
    }
  }

  return [
    http.get('/api/scim', adminOnly(() => HttpResponse.json(status()))),
    http.put(
      '/api/scim/mappings',
      adminOnly(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as { mappings?: ScimMapping[]; admin_group?: string } | null
        if (!body || !Array.isArray(body.mappings)) return error(400, 'invalid JSON body')
        if (body.mappings.length > MAPPINGS_MAX) return error(400, 'at most 100 group mappings')
        const seen = new Set<string>()
        const list: MockScim['mappings'] = []
        for (const m of body.mappings) {
          const group = String(m.group ?? '').trim()
          if (!group || group.length > GROUP_MAX || CONTROL.test(group)) return error(400, 'a group is 1 to 256 characters long')
          if (!ROLES.includes(m.role)) return error(400, 'a team role must be admin, editor or viewer')
          const key = `${group.toLowerCase()}\u0000${m.team_id}`
          if (seen.has(key)) return error(400, 'a group is mapped to the same team twice')
          seen.add(key)
          if (!db.state.teams.some((t) => t.id === m.team_id)) return error(400, 'unknown team')
          list.push({ group, team_id: m.team_id, role: m.role })
        }
        const s = scimState(db)
        if (body.admin_group !== undefined) {
          const g = String(body.admin_group).trim()
          if (g.length > GROUP_MAX) return error(400, 'the admin group is at most 256 characters long')
          s.admin_group = g
        }
        s.mappings = list
        db.record('scim.mappings', 'scim', 0, 'group mappings')
        db.save()
        return HttpResponse.json(status())
      }),
    ),
    http.get('/api/scim/tokens', adminOnly(() => HttpResponse.json([...scimState(db).tokens].sort((a, b) => b.id - a.id)))),
    http.post(
      '/api/scim/tokens',
      adminOnly(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as { name?: string } | null
        const name = String(body?.name ?? '').trim()
        if (!name || [...name].length > NAME_MAX || CONTROL.test(name)) return error(400, 'name is required (at most 100 characters)')
        const s = scimState(db)
        if (s.tokens.length >= TOKENS_MAX) return error(409, 'too many SCIM tokens (at most 5): revoke unused ones first')
        const token = sampleToken()
        const created: ScimToken = {
          id: Math.max(0, ...s.tokens.map((t) => t.id)) + 1,
          name,
          prefix: token.slice(0, PREFIX.length + 4),
          created_at: db.now().toISOString(),
          last_used_at: null,
          created_by: db.state.users[0]?.email ?? '',
        }
        s.tokens.push(created)
        db.record('scim_token.create', 'scim_token', created.id, name)
        db.save()
        return HttpResponse.json({ ...created, token }, { status: 201 })
      }),
    ),
    http.delete(
      '/api/scim/tokens/:id',
      adminOnly(({ params }) => {
        const s = scimState(db)
        const gone = s.tokens.find((t) => t.id === Number(params.id))
        if (!gone) return error(404, 'SCIM token not found')
        s.tokens = s.tokens.filter((t) => t !== gone)
        db.record('scim_token.revoke', 'scim_token', gone.id, gone.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.get(
      '/api/scim/users',
      adminOnly(() => {
        const s = scimState(db)
        const out: ScimProvisionedUser[] = []
        for (const p of s.users) {
          const u = db.state.users.find((x) => x.id === p.id)
          if (!u) continue
          out.push({
            id: u.id,
            email: u.email,
            role: u.role,
            user_name: p.user_name,
            external_id: p.external_id,
            display_name: p.display_name,
            active: !u.disabled,
            created: p.created,
            groups: s.groups.filter((g) => g.members.includes(u.id)).map((g) => g.display_name),
          })
        }
        return HttpResponse.json(out)
      }),
    ),
    http.get(
      '/api/scim/groups',
      adminOnly(() => {
        const s = scimState(db)
        const out: ScimProvisionedGroup[] = s.groups.map((g) => ({
          id: g.id,
          display_name: g.display_name,
          external_id: g.external_id,
          members: g.members.length,
          admin: matches(g, s.admin_group),
          teams: s.mappings.filter((m) => matches(g, m.group)).map((m) => ({ ...m, team_name: teamName(m.team_id) })),
        }))
        return HttpResponse.json(out)
      }),
    ),
  ]
}
