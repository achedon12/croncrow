import { useQuery } from '@tanstack/react-query'
import { api, setCsrfToken } from './api'
import { keys } from './queries'

export async function fetchSession() {
  const session = await api.session()
  setCsrfToken(session.csrf_token)
  return session
}

export const sessionQuery = { queryKey: keys.session, queryFn: fetchSession, retry: false, staleTime: 5 * 60_000 }
export const setupQuery = { queryKey: keys.setup, queryFn: api.setupStatus, retry: 1, staleTime: Infinity }

export const useSession = (enabled = true) => useQuery({ ...sessionQuery, enabled })
export const useSetupStatus = () => useQuery(setupQuery)

/** Only same-site paths, so the login page can't be used as an open redirect. */
export function safeNext(next: string | null): string {
  return next && next.startsWith('/') && !next.startsWith('//') ? next : '/'
}
