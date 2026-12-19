// End-to-end against a real croncrow server started on a fresh data directory
// (../e2e/start-server.sh) and fed by the fake agent (../e2e/fake-agent.mjs).
//
//   E2E_BASE_URL=http://127.0.0.1:18080 npx playwright test --project=real
import { expect, test, type Page } from '@playwright/test'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
/** The token the first-run setup asks for (CRONCROW_SETUP_TOKEN in ../e2e/start-server.sh). */
const SETUP_TOKEN = process.env.E2E_SETUP_TOKEN ?? 'croncrow-e2e-setup-token'

interface FakeAgentModule {
  runFakeAgent: (options: { server: string; token: string; hostname?: string }) => Promise<{ hostname: string; accepted: number }>
  BACKUP_OUTPUT: string
}

async function loadFakeAgent(): Promise<FakeAgentModule> {
  const path = resolve(import.meta.dirname, '../../../e2e/fake-agent.mjs')
  return (await import(pathToFileURL(path).href)) as FakeAgentModule
}

test.describe.configure({ mode: 'serial' })

let page: Page

test.beforeAll(async ({ browser }) => {
  page = await browser.newPage()
})

test.afterAll(async () => {
  await page.close()
})

test('first setup creates the admin account', async () => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/setup$/)
  // The link the server prints in its log carries the token.
  await page.goto(`/setup?token=${encodeURIComponent(SETUP_TOKEN)}`)
  await expect(page.getByLabel('Setup token')).toHaveValue(SETUP_TOKEN)
  await page.getByLabel('Email').fill(ADMIN.email)
  await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
  await page.getByLabel('Confirm password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Create Account' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
  await expect(page.getByText('No servers yet')).toBeVisible()
})

test('sign out and sign in again', async () => {
  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/login$/)
  await page.getByLabel('Email').fill(ADMIN.email)
  await page.getByLabel('Password').fill(ADMIN.password)
  await page.getByRole('button', { name: 'Sign In' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
})

test('an enrollment token registers the fake agent', async ({ baseURL }) => {
  await page.goto('/agents')
  await page.getByRole('button', { name: 'Create Token' }).first().click()
  const form = page.getByRole('dialog', { name: 'Create Token' })
  await form.getByLabel('Name').fill('E2E')
  await form.getByRole('button', { name: 'Create Token' }).click()
  const created = page.getByRole('dialog', { name: 'Token created' })
  const token = (await created.getByTestId('enrollment-token').textContent())?.trim() ?? ''
  expect(token).not.toBe('')
  await expect(created.getByTestId('install-command')).toContainText(token)
  await created.getByRole('button', { name: 'Done' }).click()
  await expect(page.getByRole('main')).toContainText('E2E')

  const { runFakeAgent } = await loadFakeAgent()
  const result = await runFakeAgent({ server: baseURL!, token })
  expect(result.accepted).toBeGreaterThan(0)
})

test('the jobs show up and can be filtered', async () => {
  await page.goto('/jobs')
  const main = page.getByRole('main')
  await expect(main.getByText('4 jobs')).toBeVisible()
  await main.getByRole('button', { name: /^Failing/ }).click()
  await expect(page).toHaveURL(/status=failing/)
  await expect(main.getByText('1 job', { exact: true })).toBeVisible()
  await expect(main.getByRole('table').getByText('e2e-web-1').first()).toBeVisible()
})

test('the failed run shows its coloured output', async () => {
  await page.getByRole('main').getByRole('link').filter({ hasText: /backup/ }).first().click()
  await expect(page.getByRole('heading', { level: 1 })).toContainText('backup')
  await expect(page.getByRole('main')).toContainText('/usr/local/bin/backup-db.sh --all')
  const output = page.getByRole('region', { name: 'Run output' })
  await expect(output).toContainText('No space left on device')
  await expect(output.getByText('ERROR', { exact: true })).toHaveClass(/ansi-red-fg/)
  await expect(page.getByRole('region', { name: 'Full tracking' })).toContainText('On')
})

test('full tracking can be requested on the cron-log job', async () => {
  await page.goto('/jobs?q=cache%3Aprune')
  await page.getByRole('main').getByRole('link').filter({ hasText: /artisan|cache|php/ }).first().click()
  const tracking = page.getByRole('region', { name: 'Full tracking' })
  await tracking.getByRole('button', { name: 'Enable Full Tracking' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Enable Full Tracking' }).click()
  await expect(tracking).toContainText('Waiting for the agent')
})

test('the overview shows the failure', async () => {
  await page.goto('/')
  const main = page.getByRole('main')
  await expect(main.getByRole('region', { name: /1 job failing/ })).toContainText('4 jobs on 1 host')
  await expect(main.getByRole('region', { name: 'Recent failures' })).toContainText('backup')
  await expect(main.getByRole('region', { name: 'Last 24 hours' })).toContainText('e2e-web-1')
})

test('the host page lists its jobs', async () => {
  await page.goto('/hosts')
  await page.getByRole('main').getByRole('link', { name: 'e2e-web-1' }).first().click()
  await expect(page.getByRole('heading', { level: 1, name: 'e2e-web-1' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Scheduled jobs' })).toContainText('certbot')
})

test('a push check records pings, with their output', async () => {
  await page.goto('/checks')
  await page.getByRole('button', { name: 'New Check' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New Check' })
  await dialog.getByLabel('Name').fill('e2e push')
  await dialog.getByRole('button', { name: 'Create Check' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'e2e push' })).toBeVisible()
  const url = (await page.getByTestId('ping-url').textContent())!.trim()
  expect(url).toMatch(/\/ping\/[0-9a-f-]{36}$/)

  const failed = await page.request.post(`${url}/3`, { data: 'disk full' })
  expect(failed.status()).toBe(200)
  await page.reload()
  await expect(page.getByRole('main').getByText('Failing').first()).toBeVisible()
  await expect(page.getByRole('region', { name: 'Run output' })).toContainText('disk full')

  expect((await page.request.get(url)).status()).toBe(200)
  expect((await page.request.get(url.replace(/[0-9a-f]{12}$/, '000000000000'))).status()).toBe(404)
  await page.reload()
  await expect(page.getByRole('main').getByText('OK').first()).toBeVisible()
})

test('a read-only API token reads but cannot change anything', async ({ playwright, baseURL }) => {
  await page.goto('/settings?tab=tokens')
  await page.getByRole('button', { name: 'Create Token' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Create Token' })
  await dialog.getByLabel('Name').fill('e2e script')
  await dialog.getByRole('button', { name: 'Create Token' }).click()
  const created = page.getByRole('dialog', { name: 'Token created' })
  const token = (await created.getByTestId('api-token').textContent())!.trim()
  expect(token).toMatch(/^ccro_/)
  await created.getByRole('button', { name: 'Done' }).click()

  const api = await playwright.request.newContext({ baseURL, extraHTTPHeaders: { Authorization: `Bearer ${token}` } })
  const jobs = await api.get('/api/jobs')
  expect(jobs.status()).toBe(200)
  expect(((await jobs.json()) as { total: number }).total).toBeGreaterThan(0)
  expect((await api.get('/api/settings')).status()).toBe(401)
  expect((await api.post('/api/silences', { data: { scope: 'all', duration_minutes: 60 } })).status()).not.toBe(201)
  await api.dispose()
})

test('silences, the calendar and a status badge', async () => {
  await page.goto('/silences')
  await page.getByRole('button', { name: 'New Silence' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New Silence' })
  await dialog.getByLabel(/Reason/).fill('e2e maintenance')
  await dialog.getByRole('button', { name: 'Start Silence' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('status').filter({ hasText: 'All alerts are silenced until' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Silences' })).toContainText('e2e maintenance')

  await page.goto('/calendar')
  await expect(page.getByRole('region', { name: 'e2e-web-1' })).toBeVisible()

  await page.goto('/jobs')
  await page.getByRole('main').getByRole('link', { name: /certbot/ }).first().click()
  await page.getByRole('region', { name: 'Status badge' }).getByRole('button', { name: 'Turn On' }).click()
  const code = (await page.getByTestId('badge-code').textContent())!
  const badge = code.match(/\((.+\.svg)\)/)![1]!
  const svg = await page.request.get(badge)
  expect(svg.status()).toBe(200)
  expect(svg.headers()['content-type']).toContain('image/svg+xml')
})

test('a viewer reads the jobs and the server refuses their changes', async ({ browser, baseURL }) => {
  await page.goto('/settings?tab=users')
  await page.getByRole('button', { name: 'Add a user' }).click()
  const dialog = page.getByRole('dialog', { name: 'Add a user' })
  await dialog.getByLabel('Email').fill('viewer@example.com')
  await dialog.getByLabel('Password', { exact: true }).fill('viewer password 1')
  await dialog.getByLabel('Confirm the password').fill('viewer password 1')
  await dialog.getByRole('button', { name: 'Add a user' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('listitem').filter({ hasText: 'viewer@example.com' })).toContainText('Default: Viewer')

  const context = await browser.newContext({ baseURL })
  const viewer = await context.newPage()
  await viewer.goto('/login')
  await viewer.getByLabel('Email').fill('viewer@example.com')
  await viewer.getByLabel('Password').fill('viewer password 1')
  await viewer.getByRole('button', { name: 'Sign In' }).click()
  await expect(viewer.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
  await viewer.goto('/jobs')
  await expect(viewer.getByRole('main').getByRole('link', { name: /certbot/ }).first()).toBeVisible()

  // Even with a valid session and CSRF token, the server refuses a change.
  const session = (await (await viewer.request.get('/api/session')).json()) as { role: string; csrf_token: string }
  // A member who views the Default team, where the agents' hosts are.
  expect(session.role).toBe('member')
  const denied = await viewer.request.post('/api/enrollment-tokens', {
    data: { name: 'nope' },
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: baseURL! },
  })
  expect(denied.status()).toBe(403)
  expect((await viewer.request.get('/api/users')).status()).toBe(403)
  await context.close()
})
