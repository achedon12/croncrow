// End-to-end checks of the 0.6 features against the real server, after
// server.spec.ts has set it up: a Mac's agent reports launchd jobs, and the
// output of two of its runs is compared in the interface.
import { expect, test, type APIRequestContext } from '@playwright/test'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
const AGENT_API = '/api/agent/v1'

test.describe.configure({ mode: 'serial' })

let api: APIRequestContext
let csrf = ''
let jobId = 0

test.beforeAll(async ({ playwright, baseURL }) => {
  api = await playwright.request.newContext({ baseURL })
  const login = await api.post('/api/login', { data: ADMIN })
  expect(login.status()).toBe(204)
  csrf = ((await (await api.get('/api/session')).json()) as { csrf_token: string }).csrf_token
})

test.afterAll(async () => {
  await api.dispose()
})

test('a macOS agent reports its launchd jobs and their runs', async ({ playwright, baseURL }) => {
  const created = await api.post('/api/enrollment-tokens', { headers: { 'X-CSRF-Token': csrf }, data: { name: 'mac' } })
  expect(created.status()).toBe(201)
  const { token } = (await created.json()) as { token: string }

  const agent = await playwright.request.newContext({ baseURL })
  const host = { hostname: 'e2e-mac', os: 'macOS 15.2', kernel: '24.2.0', arch: 'arm64', timezone: 'Europe/Paris', agent_version: '0.6.0', log_source: 'launchd', allow_crontab_edits: true }
  const reg = await agent.post(`${AGENT_API}/register`, { data: { token, hostname: host.hostname, host } })
  expect(reg.status()).toBe(201)
  const { api_key } = (await reg.json()) as { api_key: string }
  const auth = { Authorization: `Bearer ${api_key}` }
  expect((await agent.post(`${AGENT_API}/heartbeat`, { headers: auth, data: { host, spool_size: 0 } })).status()).toBe(200)
  const job = {
    key: '6d61636261636b75', type: 'launchd', source: '/Library/LaunchDaemons/com.example.restic.plist', user: 'root',
    schedule: '30 1 * * *', command: '/opt/homebrew/bin/restic backup /Users', description: 'com.example.restic', full_tracking: false, trackable: false,
  }
  expect((await agent.post(`${AGENT_API}/inventory`, { headers: auth, data: { host, jobs: [job] } })).status()).toBe(204)
  const at = (minutesAgo: number, seconds = 0) => new Date(Date.now() - minutesAgo * 60_000 + seconds * 1000).toISOString()
  const runs = [
    { run_id: 'launchd-e2e-1', job_key: job.key, source: 'launchd', started_at: at(24 * 60), ended_at: at(24 * 60, 30), exit_code: 0,
      output: 'using parent snapshot 1a2b3c\nAdded to the repository: 12.3 MiB\nsnapshot 4d5e6f saved\n' },
    { run_id: 'launchd-e2e-2', job_key: job.key, source: 'launchd', started_at: at(10), ended_at: at(10, 3), exit_code: 1,
      output: 'using parent snapshot 4d5e6f\nFatal: unable to open repository: connection refused\n' },
  ]
  const events = await agent.post(`${AGENT_API}/events`, { headers: auth, data: { runs } })
  expect(((await events.json()) as { accepted: number }).accepted).toBe(2)
  await agent.dispose()

  const jobs = (await (await api.get('/api/jobs?type=launchd')).json()) as { items: { id: number; label: string; status: string }[] }
  expect(jobs.items).toHaveLength(1)
  expect(jobs.items[0]).toMatchObject({ label: 'com.example.restic', status: 'failing' })
  jobId = jobs.items[0]!.id
})

test('the job page shows the launchd job and compares its two runs', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Email').fill(ADMIN.email)
  await page.getByLabel('Password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Sign In' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

  await page.goto(`/jobs/${jobId}`)
  await expect(page.getByRole('heading', { level: 1, name: 'com.example.restic' })).toBeVisible()
  await expect(page.getByText('Property list')).toBeVisible()
  await expect(page.getByText('launchd job').first()).toBeVisible()

  const history = page.getByRole('region', { name: 'Run history' })
  await history.getByRole('button', { name: 'Compare' }).click()
  const success = history.getByRole('checkbox', { name: /Succeeded/ }).first()
  await success.click()
  await expect(success).toBeChecked()
  const diff = page.getByRole('region', { name: 'Differences between the two outputs' })
  await expect(diff).toBeVisible()
  await expect(diff.getByText(/connection refused/)).toBeVisible()
  await expect(diff.getByText(/snapshot 4d5e6f saved/)).toBeVisible()
})
