// Captures every page at phone and desktop sizes, in light and dark, against the
// mock API. Skipped unless SCREENSHOTS=1 (`npm run screenshots`).
import { test, type Page } from '@playwright/test'

test.skip(!process.env.SCREENSHOTS, 'set SCREENSHOTS=1 to capture screenshots')
test.setTimeout(240_000)

const SIZES = [
  { name: 'mobile', width: 375, height: 812 },
  { name: 'desktop', width: 1280, height: 800 },
]
const THEMES = ['light', 'dark'] as const

const PAGES: { name: string; path: string; prepare?: (page: Page) => Promise<void> }[] = [
  { name: 'overview', path: '/' },
  { name: 'hosts', path: '/hosts' },
  { name: 'host', path: '/hosts/2' },
  { name: 'jobs', path: '/jobs' },
  { name: 'jobs-filtered', path: '/jobs?status=failing' },
  { name: 'job', path: '/jobs/2' },
  { name: 'job-timer', path: '/jobs/13' },
  { name: 'job-cron-log', path: '/jobs/11' },
  {
    name: 'job-tracking-dialog',
    path: '/jobs/11',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Enable Full Tracking' }).click()
    },
  },
  { name: 'alerts', path: '/alerts' },
  { name: 'notifications', path: '/notifications' },
  {
    name: 'notification-form',
    path: '/notifications',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Add Channel' }).click()
    },
  },
  { name: 'agents', path: '/agents' },
  {
    name: 'agents-created',
    path: '/agents',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Create Token' }).first().click()
      await page.getByRole('dialog').getByLabel('Name').fill('Staging servers')
      await page.getByRole('dialog').getByRole('button', { name: 'Create Token' }).click()
      await page.getByRole('dialog', { name: 'Token created' }).waitFor()
    },
  },
  { name: 'settings', path: '/settings' },
  { name: 'not-found', path: '/missing' },
  {
    name: 'drawer',
    path: '/',
    prepare: async (page) => {
      if ((page.viewportSize()?.width ?? 0) < 1024) await page.getByRole('button', { name: 'Open menu' }).click()
    },
  },
]

for (const size of SIZES) {
  for (const theme of THEMES) {
    test(`${size.name} ${theme}`, async ({ page }) => {
      await page.setViewportSize({ width: size.width, height: size.height })
      await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' })
      await page.goto('/login')
      await page.evaluate(() => localStorage.clear())
      await page.goto('/setup')
      await page.getByLabel('Email').fill('admin@example.com')
      await page.getByLabel('Password', { exact: true }).fill('correct-horse-battery')
      await page.getByLabel('Confirm password').fill('correct-horse-battery')
      await page.screenshot({ path: `e2e/screenshots/${size.name}-${theme}-setup.png`, fullPage: true })
      await page.getByRole('button', { name: 'Create Account' }).click()
      await page.getByRole('heading', { level: 1 }).waitFor()

      for (const entry of PAGES) {
        await page.goto(entry.path)
        await page.getByRole('heading', { level: 1 }).first().waitFor()
        await page.waitForLoadState('networkidle')
        await page.waitForTimeout(150)
        if (entry.prepare) {
          await entry.prepare(page)
          await page.waitForTimeout(250)
        }
        await page.screenshot({ path: `e2e/screenshots/${size.name}-${theme}-${entry.name}.png`, fullPage: !entry.prepare })
      }

      await page.getByRole('main').waitFor()
      // Sign out in the mock data only, keeping the account.
      await page.evaluate(() => {
        const state = JSON.parse(localStorage.getItem('croncrow.mock') ?? '{}') as { signedIn?: boolean }
        localStorage.setItem('croncrow.mock', JSON.stringify({ ...state, signedIn: false }))
      })
      await page.goto('/login')
      await page.getByRole('heading', { level: 1 }).waitFor()
      await page.screenshot({ path: `e2e/screenshots/${size.name}-${theme}-login.png`, fullPage: true })
    })
  }
}

