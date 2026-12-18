import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.4 features against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('run now asks for confirmation, then shows the pending request', async ({ page }) => {
    await page.goto('/jobs/10')
    await expect(page.getByRole('heading', { level: 1, name: 'pg-backup.sh' })).toBeVisible()
    await page.getByRole('button', { name: 'Run Now' }).click()
    const dialog = page.getByRole('dialog', { name: 'Run pg-backup.sh now?' })
    await expect(dialog).toContainText('outside its schedule')
    await expect(dialog).toContainText('/usr/local/bin/pg-backup.sh --all --compress=zstd')
    await expect(dialog).toContainText('db-1')
    await expect(dialog).toContainText('postgres')
    await dialog.getByRole('button', { name: 'Run Now' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByText(/waiting for the agent to pick it up/)).toBeVisible()
    await expect(page.getByRole('button', { name: 'Run Now' })).toBeDisabled()
  })

  test('acknowledging an incident', async ({ page }) => {
    await page.goto('/incidents')
    await page.getByRole('link', { name: 'sitemap-generate.sh on web-1' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'sitemap-generate.sh on web-1' })).toBeVisible()
    await page.getByRole('button', { name: 'Acknowledge' }).click()
    await expect(page.getByRole('button', { name: 'Acknowledge' })).toBeHidden()
    await expect(page.getByRole('region', { name: 'Timeline' })).toContainText('admin@example.com')
    await page.getByRole('link', { name: 'Incidents' }).first().click()
    await page.getByRole('radio', { name: 'Acknowledged' }).click()
    await expect(page.getByRole('link', { name: 'sitemap-generate.sh on web-1' })).toBeVisible()
  })

  test('the reports page filters, exports and prints', async ({ page }) => {
    await page.goto('/reports')
    await expect(page.getByRole('heading', { level: 1, name: 'Reports' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'By job' })).toContainText('sitemap-generate.sh')
    await page.getByRole('radio', { name: '7 days' }).click()
    await expect(page).toHaveURL(/\?days=7$/)
    await expect(page.getByRole('link', { name: 'Download the report by job as CSV' })).toHaveAttribute('href', '/api/reports.csv?days=7&group=jobs')
    await expect(page.getByRole('button', { name: 'Print' })).toBeVisible()
    await page.emulateMedia({ media: 'print' })
    await expect(page.getByRole('button', { name: 'Print' })).toBeHidden()
    await expect(page.getByRole('complementary', { name: 'Sidebar' })).toBeHidden()
  })

  test('searching run output from the command palette', async ({ page }) => {
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()
    await page.keyboard.press('ControlOrMeta+k')
    const palette = page.getByRole('dialog', { name: 'Command palette' })
    await palette.getByRole('combobox').fill('Forbidden')
    await palette.getByRole('option', { name: /Search “Forbidden” in run output/ }).click()
    await expect(page).toHaveURL(/\/search\?q=Forbidden&scope=output$/)
    const output = page.getByRole('region', { name: 'Run output' })
    await expect(output.locator('mark').first()).toHaveText('Forbidden')
  })

  test('creating a status page', async ({ page }) => {
    await page.goto('/status-pages')
    await page.getByRole('button', { name: 'Add Status Page' }).click()
    const dialog = page.getByRole('dialog', { name: 'New status page' })
    await expect(dialog).toContainText('The label is all the public sees')
    await dialog.getByLabel('Title').fill('Backups')
    await dialog.getByRole('button', { name: 'Add Item' }).click()
    const item = dialog.getByRole('group', { name: 'Item 1' })
    await item.getByLabel('Job').selectOption('10')
    await item.getByLabel(/Public label/).fill('Database backup')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('group', { name: 'Actions for Backups' })).toBeVisible()
    await expect(page.getByTestId('status-page-url')).toHaveCount(2)
  })
})
