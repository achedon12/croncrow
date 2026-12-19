import { expect, test } from '@playwright/test'
import { ADMIN, SETUP_TOKEN, useReadyMock } from './helpers'

test.describe('against the mock API', () => {
  test('first setup, then sign out and sign in again', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/setup$/)
    await expect(page.getByRole('heading', { name: 'Welcome to Croncrow' })).toBeVisible()

    // The link printed in the server log carries the token; it leaves the address bar once read.
    await page.goto(`/setup?token=${SETUP_TOKEN}`)
    await expect(page.getByLabel('Setup token')).toHaveValue(SETUP_TOKEN)
    await expect(page).toHaveURL(/\/setup$/)

    await page.getByLabel('Email').fill(ADMIN.email)
    await page.getByLabel('Password', { exact: true }).fill('short')
    await page.getByLabel('Confirm password').fill('short')
    await page.getByRole('button', { name: 'Create Account' }).click()
    await expect(page.getByText('Use at least 10 characters.')).toBeVisible()

    await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
    await page.getByLabel('Confirm password').fill(ADMIN.password)
    await page.getByRole('button', { name: 'Create Account' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

    await page.getByRole('button', { name: 'Account menu' }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/login$/)

    await page.getByLabel('Email').fill(ADMIN.email)
    await page.getByLabel('Password', { exact: true }).fill('wrong password')
    await page.getByRole('button', { name: 'Sign In' }).click()
    await expect(page.getByRole('alert')).toContainText('Wrong email or password.')

    await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
    await page.getByRole('button', { name: 'Sign In' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
  })

  test('overview shows the fleet health', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/')
    const main = page.getByRole('main')
    await expect(main.getByRole('region', { name: /4 jobs failing/ })).toContainText('42 jobs on 9 hosts')
    await expect(main.getByRole('region', { name: 'Last 24 hours' })).toContainText(/\d+ runs/)
    await expect(main.getByRole('region', { name: 'Recent failures' })).toContainText('sitemap-generate.sh')
    await expect(main.getByRole('region', { name: 'Missed runs', exact: true })).toContainText('vacuumdb')
    await expect(main.getByRole('region', { name: 'Offline hosts' })).toContainText('pi-garage')
  })

  test('filter jobs, open one and read its logs', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs')
    const main = page.getByRole('main')
    await expect(main.getByText('42 jobs')).toBeVisible()

    await main.getByRole('button', { name: /^Failing/ }).click()
    await expect(page).toHaveURL(/status=failing/)
    await expect(main.getByText('4 jobs')).toBeVisible()
    await expect(main.getByRole('link', { name: 'artisan schedule:run' })).toHaveCount(0)

    await page.getByRole('searchbox', { name: 'Search jobs' }).fill('sitemap')
    await expect(page).toHaveURL(/q=sitemap/)
    await expect(main.getByText('1 job', { exact: true })).toBeVisible()

    await main.getByRole('link', { name: 'sitemap-generate.sh' }).first().click()
    await expect(page.getByRole('heading', { level: 1, name: 'sitemap-generate.sh' })).toBeVisible()
    await expect(main.getByText('Every day at 02:30')).toBeVisible()

    const output = page.getByRole('region', { name: 'Run output' })
    await expect(output).toContainText('403 Forbidden')
    await page.getByLabel('Search output').fill('sitemap')
    await expect(main.getByText('1 of 4', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Next match' }).click()
    await expect(main.getByText('2 of 4', { exact: true })).toBeVisible()
    await page.getByLabel('Search output').press('Shift+Enter')
    await expect(main.getByText('1 of 4', { exact: true })).toBeVisible()
    await expect(output.locator('mark')).toHaveCount(4)

    // An older, successful run.
    await page.getByRole('region', { name: 'Run history' }).getByRole('button', { name: /Succeeded/ }).first().click()
    await expect(output).toContainText('Sitemaps submitted')
  })

  test('enable full tracking on a cron line', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs?q=vacuumdb')
    await page.getByRole('main').getByRole('link', { name: 'vacuumdb' }).first().click()
    const tracking = page.getByRole('region', { name: 'Full tracking' })
    await expect(tracking).toContainText('Off')
    await tracking.getByRole('button', { name: 'Enable Full Tracking' }).click()

    const dialog = page.getByRole('dialog', { name: 'Enable full tracking?' })
    await expect(dialog).toContainText('croncrow-agent run --job')
    await dialog.getByRole('button', { name: 'Enable Full Tracking' }).click()
    await expect(dialog).toBeHidden()
    await expect(tracking).toContainText('Waiting for the agent')
    await expect(tracking.getByRole('button', { name: 'Enable Full Tracking' })).toBeDisabled()
  })

  test('full tracking is explained, not offered, where it is not possible', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs?q=restic+backup')
    await page.getByRole('main').getByRole('link', { name: 'restic backup' }).first().click()
    const tracking = page.getByRole('region', { name: 'Full tracking' })
    await expect(tracking).toContainText('allow_crontab_edits: false')
    await expect(tracking.getByRole('button', { name: 'Enable Full Tracking' })).toBeDisabled()
  })

  test('create an enrollment token and copy the install command', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await useReadyMock(page)
    await page.goto('/agents')
    await page.getByRole('button', { name: 'Create Token' }).first().click()
    const form = page.getByRole('dialog', { name: 'Create Token' })
    await form.getByRole('button', { name: 'Create Token' }).click()
    await expect(form.getByText('Required.')).toBeVisible()
    await form.getByLabel('Name').fill('Staging')
    await form.getByRole('radio', { name: 'Several servers' }).click()
    await form.getByLabel('Number of servers').fill('4')
    await form.getByLabel('Expires').selectOption('168')
    await form.getByRole('button', { name: 'Create Token' }).click()

    const created = page.getByRole('dialog', { name: 'Token created' })
    await expect(created.getByTestId('install-command')).toContainText("| CRONCROW_TOKEN='ccen_")
    await created.getByRole('button', { name: 'Copy' }).first().click()
    await expect(created.getByRole('button', { name: 'Copied' })).toBeVisible()
    const clip = await page.evaluate(() => navigator.clipboard.readText())
    expect(clip).toMatch(/^curl -fsSL '.*\/install\.sh' \| CRONCROW_TOKEN='ccen_\w+' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server '.*'$/)
    await created.getByRole('button', { name: 'Done' }).click()
    await expect(page.getByRole('main')).toContainText('Staging')
    await expect(page.getByRole('main')).toContainText('0 of 4')
  })

  test('navigate with the bottom bar and the More sheet on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 760 })
    await useReadyMock(page)
    await page.goto('/')
    await expect(page.getByRole('complementary', { name: 'Sidebar' })).toBeHidden()
    const bar = page.getByRole('navigation', { name: 'Main' })
    await bar.getByRole('link', { name: 'Hosts' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Hosts' })).toBeVisible()

    await bar.getByRole('button', { name: 'More' }).click()
    const more = page.getByRole('dialog', { name: 'More' })
    await expect(more).toBeVisible()
    await more.getByRole('link', { name: 'Agents' }).click()
    await expect(more).toBeHidden()
    await expect(page.getByRole('heading', { level: 1, name: 'Agents' })).toBeVisible()

    for (const path of ['/', '/jobs', '/jobs/2', '/hosts/2', '/alerts', '/notifications', '/agents', '/settings', '/checks', '/jobs/902', '/calendar', '/silences', '/settings?tab=tokens']) {
      await page.goto(path)
      await page.getByRole('heading', { level: 1 }).first().waitFor()
      await page.waitForLoadState('networkidle')
      const width = await page.evaluate(() => document.documentElement.scrollWidth)
      expect(width, path).toBeLessThanOrEqual(360)
    }
  })

  test('the setup and sign-in pages fit a phone', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 760 })
    await page.goto(`/setup?token=${SETUP_TOKEN}`)
    await page.getByRole('heading', { level: 1 }).waitFor()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    await page.goto('/login')
    await page.getByRole('heading', { level: 1 }).waitFor()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  })

  test('the command palette opens with the keyboard and jumps to a job', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+k')
    const palette = page.getByRole('dialog', { name: 'Command palette' })
    await expect(palette).toBeVisible()
    await palette.getByRole('combobox').fill('pg-dump')
    await expect(palette.getByRole('option', { name: /pg-dump-s3\.timer/ })).toBeVisible()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('heading', { level: 1, name: 'pg-dump-s3.timer' })).toBeVisible()
  })

  test('theme, mode and language persist without a flash', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/settings')
    await page.getByRole('radio', { name: /Fjord/ }).click()
    await page.getByRole('radio', { name: 'Dark' }).click()
    await page.getByRole('combobox', { name: 'Language' }).selectOption('fr')
    await expect(page.getByRole('heading', { level: 1, name: 'Réglages' })).toBeVisible()
    const html = page.locator('html')
    await expect(html).toHaveAttribute('data-theme', 'fjord')
    await expect(html).toHaveAttribute('data-mode', 'dark')

    // theme-init.js sets everything before the app runs.
    await page.route('**/src/main.tsx', (route) => route.abort())
    await page.reload()
    await expect(html).toHaveAttribute('data-theme', 'fjord')
    await expect(html).toHaveAttribute('data-mode', 'dark')
    await expect(html).toHaveAttribute('lang', 'fr')
    await page.unroute('**/src/main.tsx')
    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: 'Réglages' })).toBeVisible()
  })

  test('create a push check and copy its ping URL', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'])
    await useReadyMock(page)
    await page.goto('/checks')
    await page.getByRole('button', { name: 'New Check' }).click()
    const dialog = page.getByRole('dialog', { name: 'New Check' })
    await dialog.getByLabel('Name').fill('Laptop backup')
    await dialog.getByRole('radio', { name: 'Cron schedule' }).click()
    await dialog.getByLabel('Cron expression').fill('30 4 * * *')
    await dialog.getByRole('button', { name: 'Create Check' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Laptop backup' })).toBeVisible()
    const url = page.getByTestId('ping-url')
    await expect(url).toContainText('/ping/')
    await page.getByRole('region', { name: 'Ping URL' }).getByRole('button', { name: 'Copy' }).first().click()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(await url.textContent())
    await page.getByRole('radio', { name: 'Kubernetes' }).click()
    await expect(page.getByTestId('ping-snippet')).toContainText('kind: CronJob')
  })

  test('silence everything and see the banner everywhere', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/silences')
    await page.getByRole('button', { name: 'New Silence' }).click()
    const dialog = page.getByRole('dialog', { name: 'New Silence' })
    await dialog.getByRole('radio', { name: '1 hr' }).click()
    await dialog.getByRole('button', { name: 'Start Silence' }).click()
    await expect(dialog).toBeHidden()
    await page.goto('/jobs')
    await expect(page.getByRole('status').filter({ hasText: 'All alerts are silenced until' })).toBeVisible()
    await page.goto('/calendar')
    await expect(page.getByRole('heading', { level: 1, name: 'Calendar' })).toBeVisible()
    await page.getByRole('radio', { name: 'Next 7 days' }).click()
    await expect(page.getByRole('region', { name: 'db-1' }).getByRole('link', { name: 'vacuumdb' })).toBeVisible()
  })

  test('add a member, viewer of the Default team, in Settings, Users', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/settings?tab=users')
    await page.getByRole('button', { name: 'Add a user' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a user' })
    await dialog.getByLabel('Email').fill('reader@example.com')
    await dialog.getByLabel('Password', { exact: true }).fill('a long password')
    await dialog.getByLabel('Confirm the password').fill('a long password')
    await dialog.getByRole('button', { name: 'Add a user' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('listitem').filter({ hasText: 'reader@example.com' })).toContainText('Default: Viewer')
  })

  test('a viewer reads everything and changes nothing', async ({ page }) => {
    await useReadyMock(page, 'viewer')
    await page.goto('/jobs/2')
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Silence' })).toHaveCount(0)
    await expect(page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Agents' })).toHaveCount(0)
    await page.goto('/settings')
    await expect(page.getByRole('tab', { name: 'Users' })).toHaveCount(0)
    await expect(page.getByRole('tab', { name: 'Account' })).toBeVisible()
  })

  test('unknown pages show a 404', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/nope')
    await expect(page.getByRole('main')).toContainText('Page not found')
  })
})
