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
