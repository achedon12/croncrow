import { useQuery } from '@tanstack/react-query'
import { api, setCsrfToken } from './api'
import { keys } from './queries'
import type { Session, SessionTeam, TeamRole } from './types'

export async function fetchSession() {
  const session = await api.session()
  setCsrfToken(session.csrf_token)
  return session
}

export const sessionQuery = { queryKey: keys.session, queryFn: fetchSession, retry: false, staleTime: 5 * 60_000 }
export const setupQuery = { queryKey: keys.setup, queryFn: api.setupStatus, retry: 1, staleTime: Infinity }
export const authMethodsQuery = { queryKey: keys.authMethods, queryFn: api.authMethods, retry: 1, staleTime: Infinity }

export const useSession = (enabled = true) => useQuery({ ...sessionQuery, enabled })
export const useSetupStatus = () => useQuery(setupQuery)
/** Whether password sign-in and single sign-on are on: set by the server's configuration. */
export const useAuthMethods = () => useQuery(authMethodsQuery)

/**
 * Whether the signed-in user administers the server: settings, users,
 * channels, every team. Members get what their teams allow (useCan); the
 * interface hides what they can't use, and the server refuses it anyway.
 */
export function useIsAdmin(): boolean {
  const session = useSession()
  return session.data?.role === 'admin'
}

const rank: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }

/** Whether a role is at least another. */
export function atLeast(role: TeamRole | undefined, need: TeamRole): boolean {
  return role !== undefined && rank[role] >= rank[need]
}

/** The teams the signed-in user sees, with its role in each. */
export function useSessionTeams(): SessionTeam[] {
  return useSession().data?.teams ?? []
}

/** The caller's role in a team: admin everywhere for a server admin. */
export function teamRoleIn(session: Session | undefined, team: number | undefined): TeamRole | undefined {
  if (!session) return undefined
  if (session.role === 'admin') return 'admin'
  if (team === undefined) return undefined
  return session.teams?.find((t) => t.id === team)?.role
}

/**
 * Whether the signed-in user has at least role need in a team (the team of
 * a job, a host, a check...). Server admins can everything.
 */
export function useCan(team: number | null | undefined, need: TeamRole): boolean {
  const session = useSession().data
  if (!session) return false
  if (session.role === 'admin') return true
  if (team === undefined || team === null) return false
  return atLeast(teamRoleIn(session, team), need)
}

/** Whether the signed-in user has at least role need in one of its teams: to create something there. */
export function useCanAny(need: TeamRole): boolean {
  const session = useSession().data
  if (!session) return false
  return session.role === 'admin' || (session.teams ?? []).some((t) => atLeast(t.role, need))
}

/** The teams where the signed-in user has at least role need. */
export function useTeamsWith(need: TeamRole): SessionTeam[] {
  const session = useSession().data
  return (session?.teams ?? []).filter((t) => session?.role === 'admin' || atLeast(t.role, need))
}

/**
 * Where to go after signing in: only a path of this app. It must start with a
 * single "/" (not "//" or "/\", which browsers read as another host), and hold
 * no backslash, scheme or control character; anything else goes to "/".
 */
export function safeNext(next: string | null | undefined): string {
  if (!next || !next.startsWith('/')) return '/'
  if (next.startsWith('//') || next.includes('\\')) return '/'
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(next)) return '/'
  try {
    const url = new URL(next, 'http://croncrow.invalid')
    if (url.origin !== 'http://croncrow.invalid') return '/'
    return url.pathname + url.search + url.hash
  } catch {
    return '/'
  }
}

/**
 * The teams the signed-in user administers: what they may add things to,
 * and change. Without teams in the session (older servers), an admin
 * manages the default team.
 */
export function useAdminTeams(): SessionTeam[] {
  const session = useSession()
  const data = session.data
  if (!data) return []
  if (data.teams) return data.teams.filter((team) => team.role === 'admin')
  return data.role === 'admin' ? [{ id: 1, name: 'Default', role: 'admin' }] : []
}
