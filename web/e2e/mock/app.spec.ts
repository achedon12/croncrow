import { expect, test } from '@playwright/test'
import { ADMIN, useReadyMock } from './helpers'

test.describe('against the mock API', () => {
  test('first setup, then sign out and sign in again', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/setup$/)
    await expect(page.getByRole('heading', { name: 'Welcome to Croncrow' })).toBeVisible()

    await page.getByLabel('Email').fill(ADMIN.email)
    await page.getByLabel('Password', { exact: true }).fill('short')
    await page.getByLabel('Confirm password').fill('short')
    await page.getByRole('button', { name: 'Create Account' }).click()
    await expect(page.getByText('Use at least 10 characters.')).toBeVisible()

    await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
    await page.getByLabel('Confirm password').fill(ADMIN.password)
    await page.getByRole('button', { name: 'Create Account' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

    await page.getByRole('button', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/login$/)

    await page.getByLabel('Email').fill(ADMIN.email)
    await page.getByLabel('Password').fill('wrong password')
    await page.getByRole('button', { name: 'Sign In' }).click()
    await expect(page.getByRole('alert')).toContainText('Wrong email or password.')

    await page.getByLabel('Password').fill(ADMIN.password)
    await page.getByRole('button', { name: 'Sign In' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
  })

  test('overview shows the fleet health', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/')
    const main = page.getByRole('main')
    await expect(main.getByRole('link', { name: /Hosts online/ })).toContainText('3')
    await expect(main.getByRole('region', { name: 'Recent failures' })).toContainText('sitemap-generate.sh')
    await expect(main.getByRole('region', { name: 'Missed runs' })).toContainText('vacuumdb')
    await expect(main.getByRole('region', { name: 'Offline hosts' })).toContainText('pi-garage')
  })

  test('filter jobs, open one and read its logs', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs')
    const main = page.getByRole('main')
    await expect(main.getByText('25 jobs')).toBeVisible()

    await page.getByLabel('Status').selectOption('failing')
    await expect(page).toHaveURL(/status=failing/)
    await expect(main.getByText('2 jobs')).toBeVisible()
    await expect(main.getByRole('link', { name: 'artisan schedule:run' })).toHaveCount(0)

    await page.getByLabel('Search jobs').fill('sitemap')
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
    await form.getByLabel('Expires').selectOption('168')
    await form.getByRole('button', { name: 'Create Token' }).click()

    const created = page.getByRole('dialog', { name: 'Token created' })
    await expect(created.getByTestId('install-command')).toContainText('--token ccen_')
    await created.getByRole('button', { name: 'Copy' }).nth(1).click()
    await expect(created.getByRole('button', { name: 'Copied' })).toBeVisible()
    const clip = await page.evaluate(() => navigator.clipboard.readText())
    expect(clip).toContain('install.sh')
    await created.getByRole('button', { name: 'Done' }).click()
    await expect(page.getByRole('main')).toContainText('Staging')
  })

  test('navigate with the drawer on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 812 })
    await useReadyMock(page)
    await page.goto('/')
    await expect(page.getByRole('complementary')).toBeHidden()
    await page.getByRole('button', { name: 'Open menu' }).click()
    const drawer = page.getByRole('dialog', { name: 'Main' })
    await expect(drawer).toBeVisible()
    await drawer.getByRole('link', { name: 'Hosts' }).click()
    await expect(drawer).toBeHidden()
    await expect(page.getByRole('heading', { level: 1, name: 'Hosts' })).toBeVisible()
    const width = await page.evaluate(() => document.documentElement.scrollWidth)
    expect(width).toBeLessThanOrEqual(375)

    await page.getByRole('button', { name: 'Open menu' }).click()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog', { name: 'Main' })).toBeHidden()
  })

  test('language and theme switchers persist', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/')
    await page.getByRole('complementary').getByLabel('Language').selectOption('fr')
    await expect(page.getByRole('heading', { level: 1, name: 'Vue d’ensemble' })).toBeVisible()
    await page.getByRole('complementary').getByRole('radio', { name: 'Sombre' }).click()
    await expect(page.locator('html')).toHaveClass(/dark/)
    await page.reload()
    await expect(page.getByRole('heading', { level: 1, name: 'Vue d’ensemble' })).toBeVisible()
    await expect(page.locator('html')).toHaveClass(/dark/)
    await expect(page.locator('html')).toHaveAttribute('lang', 'fr')
  })

  test('unknown pages show a 404', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/nope')
    await expect(page.getByRole('main')).toContainText('Page not found')
  })
})
