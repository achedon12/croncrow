import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('schedule history', () => {
  it('switches the job history to its changes, with the old and new values', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/13')
    const view = await screen.findByRole('radiogroup', { name: 'History to show' })
    await user.click(within(view).getByRole('radio', { name: 'Changes' }))
    const panel = await screen.findByRole('region', { name: 'Schedule history' })
    const entries = await within(panel).findAllByRole('listitem')
    expect(entries).toHaveLength(1)
    const entry = entries[0]!
    expect(within(entry).getByText('Changed')).toBeInTheDocument()
    expect(within(entry).getByText('Schedule')).toBeInTheDocument()
    const old = within(entry).getByText('*-*-* 02:00:00')
    expect(old.closest('del')).not.toBeNull()
    expect(within(entry).getByText('*-*-* 01:30:00').closest('ins')).not.toBeNull()
    expect(within(entry).getByText('User')).toBeInTheDocument()
    expect(within(entry).getByText('postgres').closest('ins')).not.toBeNull()

    // Back to the runs.
    await user.click(within(screen.getByRole('radiogroup', { name: 'History to show' })).getByRole('radio', { name: 'Runs' }))
    expect(await screen.findByRole('region', { name: 'Run history' })).toBeInTheDocument()
  })

  it('opens the changes from the header hint of a recent change', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    await user.click(await screen.findByRole('link', { name: /^Changed / }))
    const panel = await screen.findByRole('region', { name: 'Schedule history' })
    expect(await within(panel).findAllByRole('listitem')).toHaveLength(2)
    expect(within(panel).getByText('30 3 * * *')).toBeInTheDocument()
  })

  it('says when a job has no changes', async () => {
    renderApp('/jobs/11?view=changes')
    const panel = await screen.findByRole('region', { name: 'Schedule history' })
    expect(await within(panel).findByText('No changes yet')).toBeInTheDocument()
  })

  it('lets a channel take schedule changes', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText('Schedule changes'))
    expect(within(dialog).getByText(/Command lines are never sent/)).toBeInTheDocument()
  })
})
