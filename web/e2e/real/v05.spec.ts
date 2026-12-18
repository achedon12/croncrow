// End-to-end checks of the 0.5 server features against the real server,
// after server.spec.ts has set it up and fed it with the fake agent.
import { createHmac } from 'node:crypto'
import { expect, test, type APIRequestContext } from '@playwright/test'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
const USER = { email: 'twofactor@example.com', password: 'another long password' }

test.describe.configure({ mode: 'serial' })

let api: APIRequestContext
let csrf = ''

/** The RFC 6238 code of a base32 secret at a time. */
function totp(secret: string, at = Date.now()): string {
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
  let bits = ''
  for (const c of secret.replace(/=+$/, '')) bits += alphabet.indexOf(c).toString(2).padStart(5, '0')
  const key = Buffer.from(bits.match(/.{8}/g)!.map((b) => parseInt(b, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 1000 / 30)))
  const h = createHmac('sha1', key).update(counter).digest()
  const o = h[h.length - 1]! & 0xf
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1_000_000).padStart(6, '0')
}

async function signIn(context: APIRequestContext, who: { email: string; password: string }) {
  const login = await context.post('/api/login', { data: who })
  expect(login.status()).toBe(204)
  return ((await (await context.get('/api/session')).json()) as { csrf_token: string }).csrf_token
}

test.beforeAll(async ({ playwright, baseURL }) => {
  api = await playwright.request.newContext({ baseURL })
  csrf = await signIn(api, ADMIN)
})

test.afterAll(async () => {
  await api.dispose()
})

test('an account with an authenticator app signs in in two steps', async ({ playwright, baseURL }) => {
  const created = await api.post('/api/users', { headers: { 'X-CSRF-Token': csrf }, data: { ...USER, role: 'viewer' } })
  expect(created.status()).toBe(201)

  const user = await playwright.request.newContext({ baseURL })
  const token = await signIn(user, USER)
  const setup = await user.post('/api/account/2fa/totp', { headers: { 'X-CSRF-Token': token }, data: { current_password: USER.password } })
  expect(setup.status()).toBe(200)
  const { secret, url } = (await setup.json()) as { secret: string; url: string }
  expect(url).toContain('otpauth://totp/')
  const confirm = await user.post('/api/account/2fa/totp/confirm', { headers: { 'X-CSRF-Token': token }, data: { code: totp(secret) } })
  expect(confirm.status()).toBe(200)
  expect(((await confirm.json()) as { recovery_codes: string[] }).recovery_codes).toHaveLength(10)
  await user.dispose()

  const next = await playwright.request.newContext({ baseURL })
  const login = await next.post('/api/login', { data: USER })
  expect(login.status()).toBe(200)
  expect(await login.json()).toMatchObject({ two_factor: { totp: true } })
  expect((await next.get('/api/session')).status()).toBe(401)
  // The code of the next step: the one used above can't be used twice.
  const second = await next.post('/api/login/2fa', { data: { code: totp(secret, Date.now() + 30_000) } })
  expect(second.status()).toBe(204)
  expect((await next.get('/api/session')).status()).toBe(200)
  await next.dispose()

  const users = (await (await api.get('/api/users')).json()) as { email: string; two_factor: boolean }[]
  expect(users.find((u) => u.email === USER.email)?.two_factor).toBe(true)
})

test('trends of the failed job and the heatmap of its host', async () => {
  const list = (await (await api.get('/api/incidents')).json()) as { items: { job_id: number; host_id: number; job_label: string }[] }
  const incident = list.items.find((i) => i.job_label === 'backup-db')!
  const trend = (await (await api.get(`/api/jobs/${incident.job_id}/trends?days=7`)).json()) as { days: number; points: { status: string }[] }
  expect(trend.days).toBe(7)
  expect(trend.points.some((p) => p.status === 'failed')).toBe(true)
  const map = (await (await api.get(`/api/hosts/${incident.host_id}/heatmap?days=7&tz=UTC`)).json()) as { failed: number[][]; timezone: string }
  expect(map.timezone).toBe('UTC')
  expect(map.failed.flat().reduce((a, b) => a + b, 0)).toBeGreaterThan(0)
  expect((await api.get(`/api/jobs/${incident.job_id}/trends?days=5`)).status()).toBe(400)
})

test('personal notification preferences and the configuration export', async () => {
  const saved = await api.put('/api/account/notifications', {
    headers: { 'X-CSRF-Token': csrf },
    data: { email: false, tags: [], severities: ['critical'], quiet_start: '22:00', quiet_end: '07:00', quiet_timezone: 'Europe/Paris', quiet_critical: true },
  })
  expect(saved.status()).toBe(200)
  expect(await saved.json()).toMatchObject({ set: true, severities: ['critical'], quiet_start: '22:00' })

  const yaml = await (await api.get('/api/config/export')).text()
  expect(yaml).toMatch(/^version: 1/m)
})
