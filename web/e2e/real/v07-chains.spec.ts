// End-to-end checks of 0.7 teams and job chains against the real server,
// after server.spec.ts has set it up: two push checks chained in the
// Default team, a check of another team, and a member of Default who sees
// the chain follow its pings and nothing of the other team.
import { expect, test, type APIRequestContext } from '@playwright/test'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
const MEMBER = { email: 'chains-editor@example.com', password: 'chains editor password 1' }

test.describe.configure({ mode: 'serial' })

let api: APIRequestContext
let csrf = ''
const ids = { up: 0, down: 0, other: 0, team: 0 }
const pings = { up: '', down: '' }

async function signIn(context: APIRequestContext, who: { email: string; password: string }) {
  const login = await context.post('/api/login', { data: who })
  expect(login.status()).toBe(204)
  return ((await (await context.get('/api/session')).json()) as { csrf_token: string }).csrf_token
}

async function check(name: string, team: number) {
  const created = await api.post('/api/checks', { headers: { 'X-CSRF-Token': csrf }, data: { name, period_seconds: 86400, team_id: team } })
  expect(created.status()).toBe(201)
  return (await created.json()) as { id: number; check: { ping_url: string } }
}

test.beforeAll(async ({ playwright, baseURL }) => {
  api = await playwright.request.newContext({ baseURL })
  csrf = await signIn(api, ADMIN)
})

test.afterAll(async () => {
  await api.dispose()
})

test('a server admin sets up a team, two chained checks and a member', async () => {
  const team = await api.post('/api/teams', { headers: { 'X-CSRF-Token': csrf }, data: { name: 'Chains data' } })
  expect(team.status()).toBe(201)
  ids.team = ((await team.json()) as { id: number }).id

  const up = await check('nightly-dump', 1)
  const down = await check('upload-dump', 1)
  const other = await check('data-team-export', ids.team)
  Object.assign(ids, { up: up.id, down: down.id, other: other.id })
  Object.assign(pings, { up: up.check.ping_url, down: down.check.ping_url })
  expect(pings.up).toMatch(/\/ping\//)

  const chain = await api.post('/api/chains', {
    headers: { 'X-CSRF-Token': csrf },
    data: { upstream_job_id: ids.up, downstream_job_id: ids.down, window_minutes: 30 },
  })
  expect(chain.status()).toBe(201)
  expect(await chain.json()).toMatchObject({ state: 'idle', window_minutes: 30, team_id: 1 })

  const user = await api.post('/api/users', {
    headers: { 'X-CSRF-Token': csrf },
    data: { ...MEMBER, role: 'member', teams: [{ team_id: 1, role: 'editor' }] },
  })
  expect(user.status()).toBe(201)
})

test('a member follows the chain and never sees the other team', async ({ browser, baseURL }) => {
  // The first job succeeds: the chain waits for the second.
  expect((await api.get(new URL(pings.up).pathname)).status()).toBe(200)

  const context = await browser.newContext({ baseURL })
  const page = await context.newPage()
  await page.goto('/login')
  await page.getByLabel('Email').fill(MEMBER.email)
  await page.getByLabel('Password').fill(MEMBER.password)
  await page.getByRole('button', { name: 'Sign In' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

  await page.goto('/chains')
  const row = page.getByRole('listitem', { name: 'nightly-dump → upload-dump' })
  await expect(row).toContainText('Waiting')
  await expect(row).toContainText(/within 30\s+min/)

  // The second one follows.
  expect((await api.get(new URL(pings.down).pathname)).status()).toBe(200)
  await page.reload()
  await expect(row).toContainText('Followed')

  await page.goto(`/jobs/${ids.down}`)
  const graph = page.getByRole('region', { name: 'Chain' })
  await expect(graph.getByRole('list', { name: 'Runs after' }).getByRole('link', { name: /nightly-dump/ })).toBeVisible()

  // Nothing of the other team, whatever the request.
  const session = (await (await page.request.get('/api/session')).json()) as { csrf_token: string; teams: { id: number }[] }
  expect(session.teams.map((t) => t.id)).toEqual([1])
  expect((await page.request.get(`/api/jobs/${ids.other}`)).status()).toBe(404)
  const jobs = (await (await page.request.get('/api/jobs?type=push&per_page=200')).json()) as { items: { id: number }[] }
  expect(jobs.items.map((j) => j.id)).not.toContain(ids.other)
  const sneaky = await page.request.post('/api/chains', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: baseURL! },
    data: { upstream_job_id: ids.up, downstream_job_id: ids.other },
  })
  expect(sneaky.status()).toBe(404)
  await page.goto('/teams')
  await expect(page.getByRole('region', { name: 'Teams' }).getByText('Chains data')).toHaveCount(0)
  await context.close()
})
