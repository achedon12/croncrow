import { useQuery } from '@tanstack/react-query'
import { api, setCsrfToken } from './api'
import { keys } from './queries'
import type { SessionTeam } from './types'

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
 * Whether the signed-in user may change things. Viewers only read: the
 * interface hides what they can't use, and the server refuses it anyway.
 */
export function useIsAdmin(): boolean {
  const session = useSession()
  return session.data?.role !== 'viewer'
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
