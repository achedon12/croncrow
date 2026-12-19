// Captures every page at phone and desktop sizes against the mock API: the default
// theme in light and dark, each other theme in one mode, and a few pages in French,
// German, Polish and Japanese. Skipped unless SCREENSHOTS=1 (`npm run screenshots`).
// SHOTS=crow-light,fjord-dark limits the variants; SHOT_SIZES=desktop the sizes.
// SHOT_PAGES=overview,checks the pages; SHOT_LOCALES=pl,ja the languages.
import { test, type Page } from '@playwright/test'

test.skip(!process.env.SCREENSHOTS, 'set SCREENSHOTS=1 to capture screenshots')
test.setTimeout(600_000)

const SETUP_TOKEN = 'cc-setup-demo-4f7a9c'
const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }

const SIZES = [
  { name: 'mobile', width: 375, height: 812 },
  { name: 'desktop', width: 1440, height: 900 },
].filter((size) => !process.env.SHOT_SIZES || process.env.SHOT_SIZES.split(',').includes(size.name))

const VARIANTS = [
  { theme: 'crow', mode: 'light' },
  { theme: 'crow', mode: 'dark' },
  { theme: 'fjord', mode: 'dark' },
  { theme: 'forest', mode: 'light' },
  { theme: 'dusk', mode: 'dark' },
  { theme: 'mono', mode: 'light' },
].filter(({ theme, mode }) => !process.env.SHOTS || process.env.SHOTS.split(',').includes(`${theme}-${mode}`))

const desktop = (page: Page) => (page.viewportSize()?.width ?? 0) >= 1024

const ALL_PAGES: { name: string; path: string; prepare?: (page: Page) => Promise<void> }[] = [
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
  {
    name: 'log-fullscreen',
    path: '/jobs/2',
    prepare: async (page) => {
      await page.getByLabel('Search output').fill('sitemap')
      await page.getByRole('button', { name: 'Full screen' }).click()
    },
  },
  { name: 'alerts', path: '/alerts' },
  { name: 'notifications', path: '/notifications' },
  {
    name: 'notification-form',
    path: '/notifications',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Edit #infra-alerts' }).click()
    },
  },
  { name: 'agents', path: '/agents' },
  {
    name: 'agents-create',
    path: '/agents?create=1',
    prepare: async (page) => {
      await page.getByRole('dialog').getByLabel('Name').fill('Staging servers')
      await page.getByRole('dialog').getByRole('radio', { name: 'Several servers' }).click()
    },
  },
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
  { name: 'checks', path: '/checks' },
  {
    name: 'check-form',
    path: '/checks',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'New Check' }).click()
      await page.getByRole('dialog').getByLabel('Name').fill('Laptop backup')
    },
  },
  { name: 'check', path: '/jobs/902' },
  { name: 'calendar', path: '/calendar' },
  {
    name: 'calendar-week',
    path: '/calendar',
    prepare: async (page) => {
      await page.getByRole('radio', { name: 'Next 7 days' }).click()
      await page.waitForLoadState('networkidle')
    },
  },
  { name: 'silences', path: '/silences' },
  {
    name: 'silence-form',
    path: '/silences',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'New Silence' }).click()
      await page.getByRole('dialog').getByRole('radio', { name: 'Every week' }).click()
    },
  },
  { name: 'host-outdated', path: '/hosts/3' },
  {
    name: 'job-badge',
    path: '/jobs/10',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Turn On' }).click()
      await page.getByTestId('badge-code').waitFor()
      await page.getByRole('region', { name: 'Status badge' }).scrollIntoViewIfNeeded()
    },
  },
  { name: 'settings', path: '/settings' },
  { name: 'settings-server', path: '/settings?tab=server' },
  { name: 'settings-tokens', path: '/settings?tab=tokens' },
  { name: 'settings-users', path: '/settings?tab=users' },
  { name: 'settings-push', path: '/settings?tab=notifications' },
  { name: 'jobs-tag', path: '/jobs?tag=backups' },
  { name: 'job-k8s', path: '/jobs/27' },
  { name: 'job-ofelia', path: '/jobs/30' },
  { name: 'host-cluster', path: '/hosts/5' },
  {
    name: 'notification-webhook',
    path: '/notifications',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Add Channel' }).click()
      const dialog = page.getByRole('dialog')
      await dialog.getByLabel('Type').selectOption('webhook')
      await dialog.getByText('Custom body and headers').click()
    },
  },
  { name: 'cron-helper', path: '/tools/cron?expr=30+2+*+*+*&tz=Europe%2FParis' },
  { name: 'chains', path: '/chains' },
  {
    name: 'chain-form',
    path: '/chains',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'New Chain' }).click()
      await page.getByRole('dialog', { name: 'New chain' }).waitFor()
    },
  },
  { name: 'job-chain', path: '/jobs/17' },
  { name: 'teams', path: '/teams' },
  { name: 'job-owner', path: '/jobs/10' },
  { name: 'github', path: '/github' },
  {
    name: 'checks-import',
    path: '/checks',
    prepare: async (page) => {
      await page.getByRole('button', { name: 'Import' }).click()
      await page.getByRole('dialog', { name: 'Import push checks' }).waitFor()
    },
  },
  { name: 'not-found', path: '/missing' },
  {
    name: 'palette',
    path: '/',
    prepare: async (page) => {
      await page.keyboard.press('ControlOrMeta+k')
      await page.getByRole('dialog', { name: 'Command palette' }).getByRole('combobox').fill('db')
      await page.waitForTimeout(400)
    },
  },
  {
    name: 'shortcuts',
    path: '/',
    prepare: async (page) => {
      await page.keyboard.press('?')
      await page.getByRole('dialog', { name: 'Keyboard shortcuts' }).waitFor()
    },
  },
  {
    name: 'run-diff',
    path: '/jobs/2',
    prepare: async (page) => {
      const history = page.getByRole('region', { name: 'Run history' })
      await history.getByRole('button', { name: 'Compare' }).click()
      await history.getByRole('checkbox', { name: /Succeeded/ }).first().click()
      await page.getByRole('region', { name: 'Differences between the two outputs' }).waitFor()
      await page.waitForLoadState('networkidle')
      await page.locator('#output').scrollIntoViewIfNeeded()
    },
  },
  {
    name: 'menu',
    path: '/',
    prepare: async (page) => {
      if (desktop(page)) await page.getByRole('button', { name: 'Account menu' }).click()
      else await page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'More' }).click()
    },
  },
]
// SHOT_PAGES=checks,calendar limits the pages.
const PAGES = ALL_PAGES.filter(({ name }) => !process.env.SHOT_PAGES || process.env.SHOT_PAGES.split(',').includes(name))

/**
 * A full-page capture with the viewport stretched to the whole page, so fixed
 * parts (sidebar, bottom bar) sit where they would at the end of a scroll.
 */
async function capture(page: Page, path: string, fullPage = true) {
  if (!fullPage) {
    await page.screenshot({ path })
    return
  }
  const size = page.viewportSize()!
  const height = await page.evaluate(() => document.documentElement.scrollHeight)
  if (height > size.height) {
    await page.setViewportSize({ width: size.width, height })
    await page.waitForTimeout(150)
  }
  await page.screenshot({ path })
  await page.setViewportSize(size)
}

async function settle(page: Page) {
  await page.getByRole('heading', { level: 1 }).first().waitFor()
  await page.waitForLoadState('networkidle')
  await page.waitForTimeout(200)
}

/** A fresh mock server, set up through the setup page with the token from the "log". */
async function setUp(page: Page, shot?: string) {
  await page.goto('/login')
  await page.evaluate(() => localStorage.clear())
  await page.goto(`/setup?token=${SETUP_TOKEN}`)
  await page.getByLabel('Email').fill(ADMIN.email)
  await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
  await page.getByLabel('Confirm password').fill(ADMIN.password)
  if (shot) await capture(page, shot)
  await page.getByRole('button', { name: 'Create Account' }).click()
  await page.getByRole('heading', { level: 1 }).waitFor()
}

async function appearance(page: Page, theme: string, mode: string, locale = 'en') {
  await page.evaluate(
    ([t, m, l]) => {
      localStorage.setItem('croncrow.theme', t!)
      localStorage.setItem('croncrow.mode', m!)
      localStorage.setItem('croncrow.locale', l!)
    },
    [theme, mode, locale],
  )
}

for (const size of SIZES) {
  for (const { theme, mode } of VARIANTS) {
    test(`${size.name} ${theme} ${mode}`, async ({ page }) => {
      const prefix = `e2e/screenshots/${size.name}-${theme}-${mode}`
      await page.setViewportSize({ width: size.width, height: size.height })
      await page.emulateMedia({ colorScheme: mode as 'light' | 'dark', reducedMotion: 'reduce' })
      await setUp(page)
      await appearance(page, theme, mode)
      // The setup page in this appearance, on a fresh install.
      await page.evaluate(() => {
        const state = JSON.parse(localStorage.getItem('croncrow.mock') ?? '{}') as Record<string, unknown>
        localStorage.setItem('croncrow.mock', JSON.stringify({ ...state, setupDone: false, signedIn: false }))
      })
      await page.goto(`/setup?token=${SETUP_TOKEN}`)
      await page.getByLabel('Email').fill(ADMIN.email)
      await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
      await page.getByLabel('Confirm password').fill(ADMIN.password)
      await capture(page, `${prefix}-setup.png`)
      await page.getByRole('button', { name: 'Create Account' }).click()
      await page.getByRole('heading', { level: 1 }).waitFor()

      for (const entry of PAGES) {
        await page.goto(entry.path)
        await settle(page)
        if (entry.prepare) {
          await entry.prepare(page)
          await page.waitForTimeout(300)
        }
        await capture(page, `${prefix}-${entry.name}.png`, !entry.prepare)
      }

      // Sign out in the mock data only, keeping the account.
      await page.evaluate(() => {
        const state = JSON.parse(localStorage.getItem('croncrow.mock') ?? '{}') as { signedIn?: boolean }
        localStorage.setItem('croncrow.mock', JSON.stringify({ ...state, signedIn: false }))
      })
      await page.goto('/login')
      await page.getByRole('heading', { level: 1 }).waitFor()
      await capture(page, `${prefix}-login.png`)
    })
  }

  test(`${size.name} pages in other languages`, async ({ page }) => {
    await page.setViewportSize({ width: size.width, height: size.height })
    await page.emulateMedia({ colorScheme: 'light', reducedMotion: 'reduce' })
    await page.goto('/login')
    await setUp(page)
    const locales = ['fr', 'de', 'pl', 'ja'].filter((locale) => !process.env.SHOT_LOCALES || process.env.SHOT_LOCALES.split(',').includes(locale))
    for (const locale of locales) {
      await appearance(page, 'crow', 'light', locale)
      for (const [name, path] of [
        ['overview', '/'],
        ['jobs', '/jobs'],
        ['job', '/jobs/2'],
      ] as const) {
        await page.goto(path)
        await settle(page)
        await capture(page, `e2e/screenshots/${size.name}-${locale}-${name}.png`)
      }
    }
  })
}
