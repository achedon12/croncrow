import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('GitHub Actions repositories against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('adds a repository, opens a workflow job and its run on GitHub', async ({ page }) => {
    await page.goto('/')
    await page.getByRole('complementary', { name: 'Sidebar' }).getByRole('link', { name: 'GitHub' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'GitHub Actions' })).toBeVisible()

    const seeded = page.getByTestId('github-repo-951')
    await expect(seeded).toContainText('acme/backups')
    await expect(seeded).toContainText('Polling')
    await expect(seeded).toContainText('2 scheduled workflows')

    // A new repository, written as its address; the token stays hidden.
    await page.getByRole('button', { name: 'Add a Repository' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a Repository' })
    await dialog.getByLabel('Repository').fill('https://github.com/acme/site')
    await expect(dialog.getByLabel('Access token')).toHaveAttribute('type', 'password')
    await dialog.getByLabel('Access token').fill('github_pat_11ABCDEFG0abcdefghijklmnopqrstuv')
    await dialog.getByRole('button', { name: 'Add Repository' }).click()
    await expect(dialog).toBeHidden()
    const added = page.locator('[data-testid^="github-repo-"]').filter({ hasText: 'acme/site' })
    await expect(added).toContainText('Waiting')
    await expect(added).toContainText('github_pat_…stuv')
    await expect(page.locator('body')).not.toContainText('abcdefghijklmnopqrstuv')

    // Its workflows are jobs of the GitHub host.
    await seeded.getByRole('link', { name: '2 scheduled workflows' }).click()
    await expect(page).toHaveURL(/\/jobs\?type=github/)
    await page.getByRole('link', { name: 'acme/backups: Nightly backup' }).first().click()
    await expect(page.getByRole('heading', { level: 1, name: 'acme/backups: Nightly backup' })).toBeVisible()
    const workflow = page.getByRole('region', { name: 'Workflow' })
    await expect(workflow.getByRole('link', { name: /backup\.yml/ })).toHaveAttribute('href', 'https://github.com/acme/backups/blob/main/.github/workflows/backup.yml')
    const run = page.getByRole('link', { name: /Open the run on GitHub/ })
    await expect(run).toHaveAttribute('href', /^https:\/\/github\.com\/acme\/backups\/actions\/runs\/\d+$/)
    await expect(run).toHaveAttribute('rel', 'noopener noreferrer')
    await expect(run).toHaveAttribute('target', '_blank')
  })
})
