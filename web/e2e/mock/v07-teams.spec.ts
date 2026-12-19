import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.7 teams and owners against the mock API', () => {
  test('a server admin creates a team, staffs it and moves a host into it', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/teams')
    const teams = page.getByRole('region', { name: 'Teams' })
    await expect(teams.getByText('Default', { exact: true })).toBeVisible()

    await page.getByRole('button', { name: 'New team' }).click()
    const dialog = page.getByRole('dialog', { name: 'New team' })
    await dialog.getByLabel('Name').fill('Ops')
    await dialog.getByRole('button', { name: 'Create team' }).click()
    await expect(dialog).toBeHidden()
    await teams.getByText('Ops', { exact: true }).click()

    const members = page.getByRole('region', { name: 'Members of Ops' })
    await members.getByLabel(/Add a member/).fill('auditor@example.com')
    await members.getByLabel('Role').selectOption('editor')
    await members.getByRole('button', { name: 'Add' }).click()
    await expect(members.getByLabel('Role of auditor@example.com')).toHaveValue('editor')

    await page.goto('/hosts/1')
    const host = page.getByRole('region', { name: 'Team' })
    await host.getByLabel(/Move to team/).selectOption({ label: 'Ops' })
    await host.getByRole('button', { name: 'Move' }).click()
    await expect(page.getByText('Moved to Ops')).toBeVisible()
  })

  test('the owner of a job comes from its tag until it has its own', async ({ page }) => {
    await useReadyMock(page)
    await page.goto('/jobs/10')
    const owner = page.getByRole('region', { name: 'Team and owner' })
    await expect(owner).toContainText('From the tag backups')
    await owner.getByLabel(/Set the owner/).selectOption({ label: 'dev-team@example.com' })
    await owner.getByRole('button', { name: 'Save' }).click()
    await expect(owner).toContainText('dev-team@example.com')
    await expect(owner).not.toContainText('From the tag')
  })

  test('a member sees their teams and cannot manage them', async ({ page }) => {
    await useReadyMock(page, 'viewer')
    await page.goto('/teams')
    const teams = page.getByRole('region', { name: 'Teams' })
    await expect(teams.getByText('Default', { exact: true })).toBeVisible()
    await expect(teams.getByText('Data', { exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'New team' })).toHaveCount(0)
    await expect(page.getByRole('region', { name: 'Members of Default' }).getByLabel(/Add a member/)).toHaveCount(0)
  })
})
