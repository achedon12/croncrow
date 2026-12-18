// End-to-end checks of the 0.4 server features against the real server,
// after server.spec.ts has set it up and fed it with the fake agent (the
// failed backup run, with "No space left on device" in its output).
import { expect, test, type APIRequestContext } from '@playwright/test'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }

test.describe.configure({ mode: 'serial' })

let api: APIRequestContext
let csrf = ''

test.beforeAll(async ({ playwright, baseURL }) => {
  api = await playwright.request.newContext({ baseURL })
  const login = await api.post('/api/login', { data: ADMIN })
  expect(login.status()).toBe(204)
  csrf = ((await (await api.get('/api/session')).json()) as { csrf_token: string }).csrf_token
})

test.afterAll(async () => {
  await api.dispose()
})

const headers = () => ({ 'X-CSRF-Token': csrf })

test('the failed backup opened an incident that can be acknowledged', async () => {
  const list = (await (await api.get('/api/incidents?status=active')).json()) as { items: { id: number; job_label: string; status: string }[] }
  const incident = list.items.find((i) => i.job_label === 'backup-db')
  expect(incident?.status).toBe('open')
  const ack = await api.post(`/api/incidents/${incident!.id}/ack`, { headers: headers() })
  expect(ack.status()).toBe(200)
  expect(((await ack.json()) as { status: string }).status).toBe('acknowledged')
})

test('run output is searchable', async () => {
  const res = (await (await api.get('/api/search?q=space+left&scope=output')).json()) as { runs: { snippet: string; job: { label: string } }[] }
  expect(res.runs[0]?.job.label).toBe('backup-db')
  expect(res.runs[0]?.snippet).toContain('\u0002space\u0003')
})

test('reports, storage and the audit log answer', async () => {
  const report = (await (await api.get('/api/reports?days=7')).json()) as { totals: { failed: number } }
  expect(report.totals.failed).toBeGreaterThan(0)
  const csv = await api.get('/api/reports.csv?days=7')
  expect(await csv.text()).toMatch(/^job_id,host,job,/)
  const storage = (await (await api.get('/api/storage')).json()) as { runs: number; database_bytes: number }
  expect(storage.runs).toBeGreaterThan(0)
  expect(storage.database_bytes).toBeGreaterThan(0)
  const audit = (await (await api.get('/api/audit?action=incident.')).json()) as { items: { action: string; actor: string }[] }
  expect(audit.items[0]).toMatchObject({ action: 'incident.acknowledge', actor: ADMIN.email })
})

test('a backup is made and downloaded', async () => {
  const made = await api.post('/api/backups', { headers: headers() })
  expect(made.status()).toBe(201)
  const { name } = (await made.json()) as { name: string }
  const file = await api.get(`/api/backups/${name}`)
  expect(file.status()).toBe(200)
  expect((await file.body()).subarray(0, 15).toString()).toBe('SQLite format 3')
})

test('a public status page shows labels only, under a strict policy', async ({ browser, baseURL }) => {
  const jobs = (await (await api.get('/api/jobs?q=backup')).json()) as { items: { id: number }[] }
  const created = await api.post('/api/status-pages', {
    headers: headers(),
    data: { title: 'E2E services', items: [{ kind: 'job', job_id: jobs.items[0]!.id, label: 'Nightly backup' }] },
  })
  expect(created.status()).toBe(201)
  const page = (await created.json()) as { id: number; path: string }

  // A visitor without any session.
  const context = await browser.newContext({ baseURL })
  const visitor = await context.newPage()
  const res = await visitor.goto(page.path)
  expect(res?.status()).toBe(200)
  expect(res?.headers()['content-security-policy']).toContain("default-src 'none'")
  await expect(visitor.getByRole('heading', { level: 1 })).toHaveText('E2E services')
  await expect(visitor.getByText('Nightly backup')).toBeVisible()
  const body = await visitor.content()
  expect(body).not.toContain('e2e-web-1')
  expect(body).not.toContain('No space left')

  // A new address revokes the old one.
  const rotated = await api.post(`/api/status-pages/${page.id}/rotate`, { headers: headers() })
  expect(rotated.status()).toBe(200)
  expect((await visitor.goto(page.path))?.status()).toBe(404)
  await context.close()
})
