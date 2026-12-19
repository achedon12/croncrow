import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.7 runbooks against the mock API', () => {
  test('edits a job runbook with a preview, saves it and restores an older version', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs/10#runbook')
    const panel = page.getByRole('region', { name: 'Runbook', exact: true })
    await expect(panel.getByRole('heading', { name: 'pg-backup.sh failed' })).toBeVisible()
    await expect(panel.getByRole('region', { name: 'Runbook of the tag backups' })).toBeVisible()

    await panel.getByRole('button', { name: 'Edit runbook' }).click()
    const field = panel.getByLabel('Runbook (Markdown)')
    await field.fill('## Steps\n\n1. Check **disk** space\n2. Run it again: `pg-backup.sh --all`\n\n<img src=x onerror=alert(1)>')
    await panel.getByRole('radio', { name: 'Preview' }).click()
    const preview = panel.getByRole('region', { name: 'Preview' })
    await expect(preview.getByRole('heading', { name: 'Steps' })).toBeVisible()
    await expect(preview.locator('strong')).toHaveText('disk')
    await expect(preview).toContainText('<img src=x onerror=alert(1)>')
    await expect(preview.locator('img')).toHaveCount(0)
    await panel.getByRole('button', { name: 'Save runbook' }).click()

    await expect(panel.getByRole('heading', { name: 'Steps' })).toBeVisible()
    await expect(panel).toContainText('Version 4, saved by')
    await expect(panel.locator('code', { hasText: 'pg-backup.sh --all' })).toBeVisible()

    await panel.getByRole('button', { name: 'History' }).click()
    const versions = panel.getByRole('region', { name: 'Versions' })
    await expect(versions.getByRole('listitem')).toHaveCount(4)
    await versions.getByRole('button', { name: 'View version 3' }).click()
    const dialog = page.getByRole('dialog', { name: 'Version 3' })
    await expect(dialog.getByRole('heading', { name: 'pg-backup.sh failed' })).toBeVisible()
    await dialog.getByRole('button', { name: 'Restore' }).click()
    await expect(dialog).toBeHidden()
    await expect(panel.getByRole('heading', { name: 'pg-backup.sh failed' })).toBeVisible()
    await expect(panel).toContainText('Version 5, saved by')
  })

  test('a viewer reads the runbooks without changing them', async ({ page }) => {
    await useReadyMock(page, 'viewer')
    await page.goto('/jobs/10')
    const panel = page.getByRole('region', { name: 'Runbook', exact: true })
    await expect(panel.getByRole('heading', { name: 'pg-backup.sh failed' })).toBeVisible()
    await expect(panel.getByRole('button', { name: 'Edit runbook' })).toHaveCount(0)
    await panel.getByRole('button', { name: 'History' }).click()
    await expect(panel.getByRole('button', { name: 'View version 1' })).toBeVisible()
    await expect(panel.getByRole('button', { name: /^Restore/ })).toHaveCount(0)

    await page.goto('/teams')
    const tags = page.getByRole('region', { name: 'Tag runbooks' })
    await expect(tags.getByRole('listitem', { name: 'Runbook of the tag backups' })).toBeVisible()
    await expect(tags.getByRole('button', { name: /^Edit the runbook/ })).toHaveCount(0)
  })

  test('goes from an alert to the runbook of its job', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/alerts')
    await page.getByRole('link', { name: 'Runbook' }).first().click()
    await expect(page).toHaveURL(/\/jobs\/\d+#runbook$/)
    await expect(page.getByRole('region', { name: 'Runbook', exact: true })).toBeVisible()
  })

  test('shows the runbook panel once, beside the live output', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'light' })
    await useReadyMock(page)
    await page.goto('/jobs/10')
    await expect(page.locator('section#runbook').first().getByRole('button', { name: 'Edit runbook' })).toBeVisible()
    await expect(page.locator('section#runbook')).toHaveCount(1)
  })
})
