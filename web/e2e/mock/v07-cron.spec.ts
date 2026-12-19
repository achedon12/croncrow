import { expect, test } from '@playwright/test'
import { useReadyMock } from './helpers'

test.describe('cron expression helper against the mock API', () => {
  test.beforeEach(async ({ page }) => {
    await useReadyMock(page)
  })

  test('explains a typed expression, builds one, and opens from a job', async ({ page }) => {
    await page.goto('/')
    await page.getByRole('complementary', { name: 'Sidebar' }).getByRole('link', { name: 'Cron helper' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Cron helper' })).toBeVisible()

    await page.getByLabel('Time zone', { exact: true }).fill('Europe/Paris')
    const input = page.getByLabel('Cron expression', { exact: true })
    await input.fill('30 2 * * sun')
    const meaning = page.getByRole('region', { name: 'Meaning' })
    await expect(meaning).toContainText('02:30')
    await expect(meaning).toContainText('only on Sunday')
    await expect(page.getByRole('region', { name: 'Field by field' }).getByText('On Sunday')).toBeVisible()
    const runs = page.getByRole('region', { name: 'Next runs' })
    await expect(runs.getByRole('listitem')).toHaveCount(10)
    await expect(runs).toContainText('In Europe/Paris')
    // The address keeps the expression and the zone, to share them.
    await expect(page).toHaveURL(/expr=30\+2\+\*\+\*\+sun/)
    await expect(page).toHaveURL(/tz=Europe%2FParis/)

    // A daylight-saving note, in words: the clocks change on Sundays in Paris.
    const dst = page.getByRole('region', { name: 'Daylight saving time' })
    await expect(dst).toContainText(/go forward from 02:00 to 03:00/)

    // A mistake is pointed at.
    await input.fill('0 25 * * *')
    await expect(page.getByRole('alert')).toContainText('Hour: 25 is out of range')

    // The builder writes the expression.
    const builder = page.getByRole('region', { name: 'Builder' })
    await builder.getByRole('button', { name: 'Every 15 minutes' }).click()
    await expect(input).toHaveValue('*/15 * * * *')
    await builder.getByLabel('Hour: how to set it').selectOption('between')
    await builder.getByLabel('Hour from').fill('9')
    await builder.getByLabel('Hour to').fill('17')
    await expect(input).toHaveValue('*/15 9-17 * * *')
    await expect(page.getByRole('region', { name: 'Field by field' }).getByText('In hour 9–17')).toBeVisible()
    await builder.getByRole('button', { name: '@reboot (no calendar)' }).click()
    await expect(page.getByText(/@reboot runs when the machine starts/)).toBeVisible()
    await expect(page.getByRole('region', { name: 'Next runs' })).toBeHidden()

    // From a job: its expression and zone, read-only, with a way to the page.
    await page.goto('/jobs/2')
    const schedule = page.getByRole('region', { name: 'Schedule' })
    await schedule.getByRole('button', { name: 'Explain' }).click()
    const dialog = page.getByRole('dialog', { name: 'This schedule, explained' })
    await expect(dialog.getByLabel('Time zone', { exact: true })).toHaveValue('Europe/Paris')
    await expect(dialog.getByRole('region', { name: 'Daylight saving time' })).toContainText('1 run doesn’t happen')
    await dialog.getByRole('link', { name: 'Open in the cron helper' }).click()
    await expect(page.getByRole('heading', { level: 1, name: 'Cron helper' })).toBeVisible()
    await expect(page.getByLabel('Cron expression', { exact: true })).toHaveValue('30 2 * * *')
  })
})
