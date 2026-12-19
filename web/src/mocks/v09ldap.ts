// LDAP sign-in in the demo, like the server (internal/api/ldap.go,
// docs/ldap.md). The demo directory knows one person: the demo account,
// whose username is its email's local part and whose directory password is
// its password. Every failure gets the same answer, whatever the name.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import { mockPasswordMatches, type MockDb } from './db'
import { passwordAccepted } from './v05Handlers'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const error = (status: number, message: string, code?: string) => HttpResponse.json(code ? { error: message, code } : { error: message }, { status })
const WRONG = 'wrong username or password'

/** Whether a name and password are the demo directory's person. */
function directoryAccepts(db: MockDb, username: unknown, password: unknown): boolean {
  if (typeof username !== 'string' || typeof password !== 'string' || password === '' || username.length > 256) return false
  const name = db.state.email.split('@')[0]?.toLowerCase()
  return username.trim().toLowerCase() === name && mockPasswordMatches(password, db.state.passwordHash)
}

export function ldapHandlers(db: MockDb, authed: Wrap) {
  return [
    http.post('/api/login/ldap', async ({ request }) => {
      if (!db.state.auth.ldap) return error(404, 'LDAP sign-in is not configured')
      const body = (await request.json()) as { username?: unknown; password?: unknown }
      if (!directoryAccepts(db, body.username, body.password)) return error(401, WRONG)
      if (!db.state.ldapLinked) {
        return error(403, 'an account has this email: sign in with its password and link it in Settings, or ask an admin to allow the link', 'link_required')
      }
      const second = passwordAccepted(db)
      if (second) return second
      db.state.signedIn = true
      db.newCsrf()
      db.save()
      return new HttpResponse(null, { status: 204 })
    }),
    http.post(
      '/api/account/ldap',
      authed(async ({ request }) => {
        if (!db.state.auth.ldap) return error(404, 'LDAP sign-in is not configured')
        const body = (await request.json()) as { current_password?: unknown; username?: unknown; password?: unknown }
        if (!mockPasswordMatches(body.current_password, db.state.passwordHash)) return error(403, 'the current password is wrong')
        if (!directoryAccepts(db, body.username, body.password)) return error(401, WRONG)
        db.state.ldapLinked = true
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.delete(
      '/api/account/ldap',
      authed(() => {
        db.state.ldapLinked = false
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
