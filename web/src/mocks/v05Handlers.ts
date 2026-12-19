// MSW handlers of the 0.5.0 endpoints (docs/api.md), against MockDb.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import { mockPasswordMatches, type MockDb } from './db'
import type { NotifyPrefs, NotifyPrefsInput } from '../lib/types'
import { DEMO_TOTP_QR, DEMO_TOTP_SECRET, DEMO_TOTP_URL, buildHeatmap, buildTrend, newRecoveryCodes, twoFactorEnabled, validDemoCode } from './v05'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
const noContent = () => new HttpResponse(null, { status: 204 })
const challenge = () => btoa(String(Math.random())).replace(/=+$/, '').replace(/\+/g, '-').replace(/\//g, '_')

/** Whether the signed-in account must set up two-factor authentication first. */
export function twoFactorSetupRequired(db: MockDb) {
  return Boolean(db.state.settings.require_2fa) && !twoFactorEnabled(db.state.twoFactor)
}

/** The answer to a right password: a session, or the second step when the account has a second factor. */
export function passwordAccepted(db: MockDb) {
  const tf = db.state.twoFactor
  if (twoFactorEnabled(tf)) {
    tf.loginPending = true
    db.save()
    return HttpResponse.json({ two_factor: { totp: tf.totp, passkey: tf.passkeys.length > 0, recovery: tf.codes.length > 0 } })
  }
  return null
}

export function v05Handlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const tf = () => db.state.twoFactor
  const me = () => db.state.users[0]
  const checkPassword = (password: unknown) => mockPasswordMatches(password, db.state.passwordHash)
  const finishLogin = () => {
    tf().loginPending = false
    db.state.signedIn = true
    db.newCsrf()
    db.save()
    return noContent()
  }
  const firstCodes = () => {
    if (tf().codes.length) return {}
    tf().codes = newRecoveryCodes()
    return { recovery_codes: tf().codes }
  }
  const dropCodesWithoutFactor = () => {
    if (!twoFactorEnabled(tf())) tf().codes = []
  }
  const lastFactor = (after: { totp: boolean; passkeys: number }) =>
    db.state.settings.require_2fa && !after.totp && after.passkeys === 0

  const days = (url: URL) => {
    const v = url.searchParams.get('days') ?? '30'
    return ['7', '30', '90'].includes(v) ? Number(v) : null
  }

  const prefs = (): NotifyPrefs => {
    const me = db.state.users[0]!
    const saved = db.state.notifyPrefs
    return {
      email: false,
      tags: [],
      severities: ['critical', 'warning', 'info'],
      quiet_start: '',
      quiet_end: '',
      quiet_timezone: '',
      quiet_critical: true,
      email_verified: false,
      ...saved,
      set: Boolean(saved),
      address: me.email,
      smtp_configured: true,
    }
  }

  return [
    http.get(
      '/api/account/notifications',
      authed(() => HttpResponse.json(prefs())),
    ),
    http.put(
      '/api/account/notifications',
      authed(async ({ request }) => {
        const body = (await request.json()) as NotifyPrefsInput
        if (body.severities.some((s) => !['critical', 'warning', 'info'].includes(s))) return error(400, 'severities must be among critical, warning and info')
        if ((body.quiet_start === '') !== (body.quiet_end === '')) return error(400, 'quiet_start and quiet_end must both be HH:MM, or both empty')
        if ((body.owner_channels?.length ?? 0) > 10) return error(400, 'owner_channels: at most 10 channels')
        if (body.owner_channels?.some((id) => !db.state.channels.some((c) => c.id === id))) return error(400, 'owner_channels: unknown channel')
        db.state.notifyPrefs = {
          ...body,
          owner_channels: body.owner_channels ?? db.state.notifyPrefs?.owner_channels ?? [],
          email_verified: db.state.notifyPrefs?.email_verified ?? false,
        }
        db.save()
        return HttpResponse.json(prefs())
      }),
    ),
    http.post(
      '/api/account/notifications/verify',
      authed(() => {
        if (prefs().email_verified) return error(409, 'this address is already confirmed')
        // The demo "opens" the link at once.
        const { set: _set, address: _address, smtp_configured: _smtp, ...current } = prefs()
        db.state.notifyPrefs = { ...current, email_verified: true }
        db.save()
        return new HttpResponse(null, { status: 202 })
      }),
    ),
    http.get(
      '/api/jobs/:id/trends',
      authed(({ request, params }) => {
        const d = days(new URL(request.url))
        if (!d) return error(400, 'days must be 7, 30 or 90')
        if (!db.job(Number(params.id))) return error(404, 'job not found')
        return HttpResponse.json(buildTrend(db.runsOf(Number(params.id)), d, db.now()))
      }),
    ),
    http.get(
      '/api/hosts/:id/heatmap',
      authed(({ request, params }) => {
        const d = days(new URL(request.url))
        if (!d) return error(400, 'days must be 7, 30 or 90')
        const id = Number(params.id)
        if (!db.host(id)) return error(404, 'host not found')
        const runs = db.jobs().filter((j) => j.host_id === id).flatMap((j) => db.runsOf(j.id))
        return HttpResponse.json(buildHeatmap(runs, d, db.now()))
      }),
    ),
    http.post('/api/login/2fa', async ({ request }) => {
      if (!tf().loginPending) return error(410, 'the sign-in expired: enter your password again')
      const body = (await request.json()) as { code?: string; recovery_code?: string }
      if (body.code && tf().totp && validDemoCode(body.code)) return finishLogin()
      if (body.recovery_code) {
        const code = body.recovery_code.toLowerCase().replace(/[\s-]/g, '')
        const index = tf().codes.findIndex((c) => c.replace('-', '') === code)
        if (index >= 0) {
          tf().codes.splice(index, 1)
          return finishLogin()
        }
      }
      return error(401, 'wrong code')
    }),
    http.post('/api/login/2fa/passkey/options', () => {
      if (!tf().loginPending) return error(410, 'the sign-in expired: enter your password again')
      return HttpResponse.json({
        challenge: challenge(),
        rp_id: location.hostname,
        allow_credentials: tf().passkeys.map((p) => btoa(`passkey-${p.id}`).replace(/=+$/, '')),
        timeout_ms: 300_000,
      })
    }),
    // The demo has no authenticator to check: any answer is accepted.
    http.post('/api/login/2fa/passkey', () => (tf().loginPending ? finishLogin() : error(410, 'the sign-in expired: enter your password again'))),

    http.get(
      '/api/account/2fa',
      authed(() =>
        HttpResponse.json({
          totp: tf().totp,
          passkeys: tf().passkeys,
          recovery_codes_left: tf().codes.length,
          required: Boolean(db.state.settings.require_2fa),
          available: true,
        }),
      ),
    ),
    http.post(
      '/api/account/2fa/totp',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password?: string }
        if (!checkPassword(body.current_password)) return error(403, 'the current password is wrong')
        tf().pending = true
        db.save()
        return HttpResponse.json({ secret: DEMO_TOTP_SECRET, url: DEMO_TOTP_URL, qr: DEMO_TOTP_QR })
      }),
    ),
    http.post(
      '/api/account/2fa/totp/confirm',
      authed(async ({ request }) => {
        const body = (await request.json()) as { code?: string }
        if (!tf().pending) return error(409, 'start the setup again')
        if (!body.code || !validDemoCode(body.code)) return error(400, 'wrong code: check the time on your phone and try the next one')
        Object.assign(tf(), { totp: true, pending: false })
        const out = firstCodes()
        db.record('account.totp_on', 'user', me()?.id ?? 1, db.state.email, '')
        db.save()
        return HttpResponse.json(out)
      }),
    ),
    http.delete(
      '/api/account/2fa/totp',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password?: string }
        if (!checkPassword(body.current_password)) return error(403, 'the current password is wrong')
        if (lastFactor({ totp: false, passkeys: tf().passkeys.length })) {
          return error(409, 'two-factor authentication is required on this server: add another method before removing this one')
        }
        tf().totp = false
        dropCodesWithoutFactor()
        db.record('account.totp_off', 'user', me()?.id ?? 1, db.state.email, '')
        db.save()
        return noContent()
      }),
    ),
    http.post(
      '/api/account/2fa/recovery-codes',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password?: string }
        if (!checkPassword(body.current_password)) return error(403, 'the current password is wrong')
        if (!twoFactorEnabled(tf())) return error(409, 'set up an authenticator app or a passkey first')
        tf().codes = newRecoveryCodes()
        db.record('account.recovery_codes', 'user', me()?.id ?? 1, db.state.email, '')
        db.save()
        return HttpResponse.json({ recovery_codes: tf().codes })
      }),
    ),
    http.post(
      '/api/account/2fa/passkeys/options',
      authed(async ({ request }) => {
        const body = (await request.json()) as { current_password?: string }
        if (!checkPassword(body.current_password)) return error(403, 'the current password is wrong')
        return HttpResponse.json({
          challenge: challenge(),
          rp_id: location.hostname,
          user_id: btoa('croncrow-user-1').replace(/=+$/, ''),
          user_name: db.state.email,
          algorithms: [-7, -8, -257],
          exclude_credentials: [],
          timeout_ms: 300_000,
        })
      }),
    ),
    http.post(
      '/api/account/2fa/passkeys',
      authed(async ({ request }) => {
        const body = (await request.json()) as { name?: string }
        const name = body.name?.trim() ?? ''
        if (!name || name.length > 64) return error(400, 'name the passkey (up to 64 characters)')
        tf().passkeys.push({ id: db.nextId(), name, created_at: db.now().toISOString(), last_used_at: null })
        const out = firstCodes()
        db.record('account.passkey_add', 'user', me()?.id ?? 1, db.state.email, `passkey "${name}" added`)
        db.save()
        return HttpResponse.json(out, { status: 201 })
      }),
    ),
    http.delete(
      '/api/account/2fa/passkeys/:id',
      authed(async ({ request, params }) => {
        const body = (await request.json()) as { current_password?: string }
        if (!checkPassword(body.current_password)) return error(403, 'the current password is wrong')
        const key = tf().passkeys.find((p) => p.id === Number(params.id))
        if (!key) return error(404, 'not found')
        if (lastFactor({ totp: tf().totp, passkeys: tf().passkeys.length - 1 })) {
          return error(409, 'two-factor authentication is required on this server: add another method before removing this one')
        }
        tf().passkeys = tf().passkeys.filter((p) => p !== key)
        dropCodesWithoutFactor()
        db.record('account.passkey_remove', 'user', me()?.id ?? 1, db.state.email, `passkey "${key.name}" removed`)
        db.save()
        return noContent()
      }),
    ),
    http.post(
      '/api/users/:id/2fa/reset',
      adminOnly(({ params }) => {
        const user = db.state.users.find((u) => u.id === Number(params.id))
        if (!user) return error(404, 'not found')
        if (user.id === me()?.id) return error(409, 'change your own account in Settings, Account')
        user.two_factor = false
        db.record('user.2fa_reset', 'user', user.id, user.email, '')
        db.save()
        return noContent()
      }),
    ),
  ]
}
