import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.7 live output and resource usage against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('a running fully tracked job streams its output, then shows how it ended', async ({ page }) => {
    await page.goto('/jobs/12')
    await expect(page.getByRole('heading', { level: 1, name: 'check-replication.sh' })).toBeVisible()
    const live = page.getByRole('region', { name: 'Live output' })
    await expect(live).toBeVisible()
    await expect(live.getByRole('button', { name: 'Follow' })).toHaveAttribute('aria-pressed', 'true')
    await expect(live.getByTestId('live-output')).toContainText('checking replication on db-replica-1')
    // The lines keep coming while it runs, colours included.
    await expect(live.getByTestId('live-output')).toContainText('slot replica_2 inactive')
    await expect(live.getByText('WARN')).toHaveCSS('color', /rgb/)
    await expect(live.getByTestId('live-status')).toHaveText(/Finished with exit code 0/, { timeout: 15_000 })
    await expect(live.getByTestId('live-output')).toContainText('replication healthy')

    // The finished run is in the history, with its usage.
    await live.getByRole('button', { name: 'View the run' }).click()
    await expect(page).toHaveURL(/run=\d+/)
    await expect(page.getByTestId('run-usage')).toContainText('Peak memory')
    await live.getByRole('button', { name: 'Close the live output' }).click()
    await expect(live).toBeHidden()
  })

  test('resource usage charts and alert thresholds', async ({ page }) => {
    await page.goto('/jobs/10')
    const usage = page.getByRole('region', { name: 'Resource usage' })
    await expect(usage.getByTestId('usage-charts')).toBeVisible()
    for (const title of ['CPU time', 'Peak memory', 'Disk read', 'Disk write']) await expect(usage.getByText(title, { exact: true })).toBeVisible()
    await expect(page.getByTestId('run-usage')).toContainText('CPU time')

    const alerting = page.getByRole('region', { name: 'Alerting' })
    await alerting.getByRole('spinbutton', { name: /Peak memory/ }).fill('2048')
    await alerting.getByRole('spinbutton', { name: /CPU time/ }).fill('600')
    await alerting.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('region', { name: 'Alerting' }).getByRole('spinbutton', { name: /Peak memory/ })).toHaveValue('2048')

    // A job whose agent is older: nothing measured.
    await page.goto('/jobs/23')
    await expect(page.getByRole('region', { name: 'Resource usage' }).getByTestId('usage-empty')).toContainText('Not available')
  })
})
