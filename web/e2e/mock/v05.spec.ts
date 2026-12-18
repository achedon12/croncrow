import { expect, test } from '@playwright/test'
import { ADMIN, useReadyMock } from './helpers'

test.describe('0.5 features against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('setting up an authenticator app, then signing in with a code', async ({ page }) => {
    await page.goto('/settings?tab=account')
    const panel = page.getByRole('region', { name: 'Two-factor authentication' })
    await panel.getByRole('button', { name: 'Set up' }).first().click()
    const confirm = page.getByRole('dialog', { name: 'Set up an authenticator app' })
    await confirm.getByLabel(/password/i).fill(ADMIN.password)
    await confirm.getByRole('button', { name: 'Continue' }).click()
    const setup = page.getByRole('dialog', { name: 'Set up an authenticator app' })
    await expect(setup.getByRole('img', { name: /QR/i })).toBeVisible()
    await setup.getByLabel('Code from the app').fill('123456')
    await setup.getByRole('button', { name: 'Turn On' }).click()
    const codes = page.getByRole('dialog', { name: 'Save your recovery codes' })
    await expect(codes).toContainText(/[a-z0-9]{5}-[a-z0-9]{5}/)
    await codes.getByRole('button', { name: 'I’ve saved them' }).click()
    await expect(panel.getByText('On', { exact: true })).toBeVisible()

    await page.getByRole('button', { name: 'Account menu' }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/login$/)
    await page.getByLabel('Email').fill(ADMIN.email)
    await page.getByLabel('Password', { exact: true }).fill(ADMIN.password)
    await page.getByRole('button', { name: 'Sign In' }).click()
    await page.getByLabel('Authentication code').fill('654321')
    await page.getByRole('button', { name: 'Verify' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
  })

  test('trend charts on a job, the failure heatmap on its host', async ({ page }) => {
    await page.goto('/jobs/10')
    const trends = page.getByRole('region', { name: 'Trends' })
    await expect(trends.getByText('Duration', { exact: true })).toBeVisible()
    await trends.getByRole('radio', { name: '90 days' }).click()
    await expect(trends.getByRole('radio', { name: '90 days' })).toBeChecked()
    await page.goto('/hosts/1')
    const map = page.getByRole('region', { name: 'Failures by day and hour' })
    await expect(map.getByRole('table')).toBeVisible()
  })

  test('personal notification preferences', async ({ page }) => {
    await page.goto('/settings?tab=notifications')
    const panel = page.getByRole('region', { name: 'What reaches me' })
    await panel.getByRole('switch', { name: 'Quiet hours' }).click()
    await panel.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Your notification preferences are saved.')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('region', { name: 'What reaches me' }).getByLabel('From')).toHaveValue('22:00')
  })
})
