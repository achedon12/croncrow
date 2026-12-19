// End-to-end checks of the 0.7 live output and resource usage against the
// real server, after server.spec.ts has set it up: an agent starts a fully
// tracked run, streams its output while the job page shows it, then ends
// it with its resource usage.
import { expect, test, type APIRequestContext } from '@playwright/test'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
const AGENT_API = '/api/agent/v1'

test.describe.configure({ mode: 'serial' })

let api: APIRequestContext
let agent: APIRequestContext
let csrf = ''
let auth: Record<string, string> = {}
let jobId = 0

const job = {
  key: 'e2elive000000001', type: 'cron', source: '/etc/cron.d/reindex', line: 1, user: 'root',
  schedule: '0 * * * *', command: '/usr/local/bin/reindex.sh', trackable: true, full_tracking: true,
}
const started = new Date(Date.now() - 30_000).toISOString()

test.beforeAll(async ({ playwright, baseURL }) => {
  api = await playwright.request.newContext({ baseURL })
  const login = await api.post('/api/login', { data: ADMIN })
  expect(login.status()).toBe(204)
  csrf = ((await (await api.get('/api/session')).json()) as { csrf_token: string }).csrf_token
  agent = await playwright.request.newContext({ baseURL })
})

test.afterAll(async () => {
  await agent.dispose()
  await api.dispose()
})

test('an agent starts a fully tracked run', async () => {
  const created = await api.post('/api/enrollment-tokens', { headers: { 'X-CSRF-Token': csrf }, data: { name: 'live' } })
  expect(created.status()).toBe(201)
  const { token } = (await created.json()) as { token: string }
  const host = { hostname: 'e2e-live', os: 'Debian GNU/Linux 13 (trixie)', kernel: '6.12.0', arch: 'amd64', timezone: 'UTC', agent_version: '0.7.0', log_source: 'journal', allow_crontab_edits: true }
  const reg = await agent.post(`${AGENT_API}/register`, { data: { token, hostname: host.hostname, host } })
  expect(reg.status()).toBe(201)
  auth = { Authorization: `Bearer ${((await reg.json()) as { api_key: string }).api_key}` }
  expect((await agent.post(`${AGENT_API}/inventory`, { headers: auth, data: { host, jobs: [job] } })).status()).toBe(204)
  const runs = [{ run_id: 'w-e2e00000000000000000001', job_key: job.key, source: 'wrapper', started_at: started }]
  expect((await agent.post(`${AGENT_API}/events`, { headers: auth, data: { runs } })).status()).toBe(200)
  const jobs = (await (await api.get('/api/jobs?q=reindex')).json()) as { items: { id: number }[] }
  jobId = jobs.items[0]!.id
  // Another host cannot write to the run.
  expect((await agent.post(`${AGENT_API}/runs/w-e2e00000000000000000001/output`, { data: { offset: 0, size: 1, data: 'x' } })).status()).toBe(401)
})

test('the job page shows the output as it comes, then how the run ended', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Email').fill(ADMIN.email)
  await page.getByLabel('Password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Sign In' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

  const chunk = async (offset: number, data: string) => {
    const r = await agent.post(`${AGENT_API}/runs/w-e2e00000000000000000001/output`, { headers: auth, data: { offset, size: data.length, data } })
    expect(r.status()).toBe(204)
  }
  const first = 'reindexing table events\n'
  await chunk(0, first)
  await page.goto(`/jobs/${jobId}`)
  const live = page.getByRole('region', { name: 'Live output' })
  await expect(live.getByTestId('live-output')).toContainText('reindexing table events')
  await expect(live.getByTestId('live-status')).toHaveText(/Running/)
  // Output sent while the page is open is pushed to it.
  await chunk(first.length, 'table events: \x1b[32mdone\x1b[0m\n')
  await expect(live.getByTestId('live-output')).toContainText('table events: done')

  const end = new Date().toISOString()
  const final = {
    run_id: 'w-e2e00000000000000000001', job_key: job.key, source: 'wrapper', started_at: started, ended_at: end, exit_code: 0,
    output: 'reindexing table events\ntable events: done\n',
    usage: { cpu_user_ms: 4200, cpu_system_ms: 800, max_rss_bytes: 256 * 1024 * 1024, io_read_bytes: 10 * 1024 * 1024, io_write_bytes: 2 * 1024 * 1024 },
  }
  expect((await agent.post(`${AGENT_API}/events`, { headers: auth, data: { runs: [final] } })).status()).toBe(200)
  await expect(live.getByTestId('live-status')).toHaveText(/Finished with exit code 0/)
  // The run is over: no more chunks.
  const late = await agent.post(`${AGENT_API}/runs/w-e2e00000000000000000001/output`, { headers: auth, data: { offset: 100, size: 1, data: 'x' } })
  expect(late.status()).toBe(410)

  await live.getByRole('button', { name: 'View the run' }).click()
  await expect(page.getByTestId('run-usage')).toContainText('Peak memory')
  await expect(page.getByRole('region', { name: 'Resource usage' }).getByTestId('usage-charts')).toBeVisible()
})

test('the runs export carries the resource usage', async () => {
  const csv = await (await api.get(`/api/jobs/${jobId}/runs.csv`)).text()
  const [header, row] = csv.trim().split('\n')
  expect(header).toContain('cpu_user_ms,cpu_system_ms,max_rss_bytes,io_read_bytes,io_write_bytes')
  expect(row).toContain('4200,800,268435456,10485760,2097152')
})
