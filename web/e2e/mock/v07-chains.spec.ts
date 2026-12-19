import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.7 job chains against the mock API', () => {
  test('chains a job after another from its page and sees it in the Chains view', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs/11')
    const panel = page.getByRole('region', { name: 'Chain' })
    await expect(panel).toContainText("this job doesn’t wait for another")
    await panel.getByRole('button', { name: 'Followed by…' }).click()
    const dialog = page.getByRole('dialog', { name: 'New chain' })
    await expect(dialog.getByLabel(/First job/)).toHaveValue('11')
    await dialog.getByLabel(/^Then/).selectOption({ label: 'fstrim.timer · db-1' })
    await dialog.getByLabel(/Within/).fill('30')
    await dialog.getByRole('button', { name: 'Create Chain' }).click()
    await expect(dialog).toBeHidden()
    await expect(panel.getByRole('list', { name: 'Followed by' }).getByRole('link', { name: /fstrim\.timer/ })).toBeVisible()

    await panel.getByRole('link', { name: 'All chains' }).click()
    await expect(page).toHaveURL(/\/chains$/)
    const row = page.getByRole('listitem', { name: 'vacuumdb → fstrim.timer' })
    await expect(row).toContainText(/within 30\s+min/)
    await row.getByRole('button', { name: 'Delete chain' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete chain' }).click()
    await expect(row).toHaveCount(0)
  })

  test('a viewer reads the chains without changing them', async ({ page }) => {
    await useReadyMock(page, 'viewer')
    await page.goto('/chains')
    await expect(page.getByRole('listitem', { name: 'pg-backup.sh → restic backup' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'New Chain' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Edit chain' })).toHaveCount(0)
  })
})
