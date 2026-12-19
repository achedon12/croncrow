import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

const CRONITOR_YAML = `jobs:
  db-backup:
    name: DB backup
    schedule: "30 1 * * *"
    timezone: Europe/Berlin
    grace_seconds: 600
    tags: [db]
heartbeats:
  queue-worker:
    schedule: every 10 minutes
checks:
  homepage:
    schedule: every 1 minute
`

test.describe('importing push checks against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('previews and imports a Healthchecks.io project, then a Cronitor file', async ({ page }) => {
    await page.goto('/checks')
    await expect(page.getByRole('heading', { level: 1, name: 'Push checks' })).toBeVisible()
    await page.getByRole('button', { name: 'Import' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import push checks' })
    await expect(dialog.getByText(/never stored or logged/)).toBeVisible()
    // The demo's server admin edits every team: the checks join the one chosen.
    await dialog.getByLabel('Team').selectOption({ label: 'Default' })

    // A wrong key: the server's answer, nothing else.
    await dialog.getByLabel('API key').fill('bad')
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await expect(dialog.getByText(/could not read the checks from Healthchecks.io/)).toBeVisible()

    await dialog.getByLabel('API key').fill('hcro_read_only_key')
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await expect(dialog.getByTestId('import-summary')).toHaveText('To create: 3 · Left out: 1 · Already there: 1')
    const list = dialog.getByRole('list', { name: 'Checks found' })
    await expect(list.getByText('Invoice export (Windows)')).toBeVisible()
    await expect(list.getByText(/isn’t a cron expression Croncrow can read/)).toBeVisible()
    await dialog.getByRole('button', { name: 'Import 3 checks' }).click()
    await expect(page.getByText('3 push checks imported')).toBeVisible()
    await expect(dialog).toBeHidden()
    await expect(page.getByRole('link', { name: 'Certificate renewal' })).toBeVisible()

    // Cronitor: a file is uploaded, then imported.
    await page.getByRole('button', { name: 'Import' }).click()
    await dialog.getByRole('radio', { name: 'Cronitor' }).click()
    await dialog.getByLabel('Team').selectOption({ label: 'Default' })
    await dialog.locator('input[type=file]').setInputFiles({ name: 'cronitor.yaml', mimeType: 'application/yaml', buffer: Buffer.from(CRONITOR_YAML) })
    await expect(dialog.getByLabel('Cronitor export')).toHaveValue(CRONITOR_YAML)
    await dialog.getByRole('button', { name: 'Preview' }).click()
    await expect(dialog.getByTestId('import-summary')).toHaveText('To create: 2 · Left out: 1 · Already there: 0')
    await expect(dialog.getByText('A Cronitor check monitor: only jobs and heartbeats become push checks.')).toBeVisible()
    await dialog.getByRole('button', { name: 'Import 2 checks' }).click()
    await expect(page.getByText('2 push checks imported')).toBeVisible()
    await page.getByRole('link', { name: 'DB backup' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'DB backup' })).toBeVisible()
  })
})
