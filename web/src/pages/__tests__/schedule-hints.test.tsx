import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('schedule hints', () => {
  it('shows calm hints next to the schedule of a job', async () => {
    renderApp('/jobs/2')
    const schedule = await screen.findByRole('region', { name: 'Schedule' })
    const hints = await within(schedule).findByRole('region', { name: 'Worth knowing about this schedule' })
    const items = within(hints).getAllByRole('listitem')
    expect(items).toHaveLength(2)
    expect(items[0]).toHaveTextContent(/^02:30 in Europe\/Paris falls in the hour skipped when the clocks go forward/)
    expect(items[1]).toHaveTextContent(/happens twice when the clocks go back/)
  })

  it('explains @reboot, and says nothing about a clean schedule', async () => {
    const { unmount } = renderApp('/jobs/15')
    expect(await screen.findByText(/Runs when the machine starts \(@reboot\)/)).toBeInTheDocument()
    unmount()
    renderApp('/jobs/10')
    await screen.findByRole('heading', { level: 1, name: 'pg-backup.sh' })
    expect(screen.queryByRole('region', { name: 'Worth knowing about this schedule' })).not.toBeInTheDocument()
  })

  it('checks the cron schedule typed in the push check form', async () => {
    const user = userEvent.setup()
    renderApp('/checks')
    await user.click(await screen.findByRole('button', { name: 'New Check' }))
    const dialog = await screen.findByRole('dialog', { name: 'New Check' })
    await user.click(within(dialog).getByRole('radio', { name: 'Cron schedule' }))
    const schedule = within(dialog).getByLabelText('Cron expression')
    await user.clear(schedule)
    await user.type(schedule, '0 */25 * * *')
    expect(await within(dialog).findByText(/A step of 25 hours is longer than a day/, {}, { timeout: 3000 })).toBeInTheDocument()
    await user.clear(schedule)
    await user.type(schedule, '0 3 * * *')
    await expect.poll(() => within(dialog).queryByText(/A step of 25 hours/), { timeout: 3000 }).toBeNull()
  })
})
