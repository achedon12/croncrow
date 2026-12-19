import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('0.6 features against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('keyboard shortcuts: help, go to a page, move in a list and open', async ({ page }) => {
    await page.goto('/')
    await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible()

    await page.keyboard.press('?')
    const help = page.getByRole('dialog', { name: 'Keyboard shortcuts' })
    await expect(help).toBeVisible()
    await expect(help.getByText('Next item')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(help).toBeHidden()

    await page.keyboard.press('g')
    await page.keyboard.press('j')
    await expect(page).toHaveURL(/\/jobs$/)
    await expect(page.getByRole('heading', { level: 1, name: 'Jobs' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'vacuumdb' }).first()).toBeVisible()

    // "/" goes to the search field, and letters typed there stay there.
    await page.keyboard.press('/')
    const search = page.getByRole('searchbox', { name: 'Search jobs' })
    await expect(search).toBeFocused()
    await page.keyboard.type('gh')
    await expect(search).toHaveValue('gh')
    await expect(page).toHaveURL(/\/jobs/)
    await search.fill('')
    await search.blur()

    await page.keyboard.press('j')
    const first = page.locator('main [data-shortcut-item]:visible').first()
    await expect(first).toBeFocused()
    await page.keyboard.press('j')
    await page.keyboard.press('k')
    await expect(first).toBeFocused()
    const label = await first.textContent()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('heading', { level: 1, name: label ?? '' })).toBeVisible()

    await page.keyboard.press('g')
    await page.keyboard.press('h')
    await expect(page).toHaveURL(/\/hosts$/)
  })

  test('comparing the output of two runs, side by side then on a phone', async ({ page }) => {
    await page.goto('/jobs/2')
    const history = page.getByRole('region', { name: 'Run history' })
    await history.getByRole('button', { name: 'Compare' }).click()
    await expect(page.getByText('Pick one more run to compare.')).toBeVisible()
    const success = history.getByRole('checkbox', { name: /Succeeded/ }).first()
    // The pick goes through the URL, so the box shows checked once the page has followed.
    await success.click()
    await expect(success).toBeChecked()

    const diff = page.getByRole('region', { name: 'Differences between the two outputs' })
    await expect(diff).toBeVisible()
    await expect(diff.getByText(/403 Forbidden/)).toBeVisible()
    await expect(diff.locator('.grid-cols-2').first()).toBeVisible()
    await expect(page.getByText(/lines added/)).toBeVisible()

    // The comparison is in the URL; on a phone it reads in one column.
    const url = page.url()
    await page.setViewportSize({ width: 375, height: 812 })
    await page.goto(url)
    await expect(diff).toBeVisible()
    await expect(diff.locator('.grid-cols-2')).toHaveCount(0)
    await expect(diff.getByText(/Sitemaps submitted/)).toBeVisible()
  })
})
