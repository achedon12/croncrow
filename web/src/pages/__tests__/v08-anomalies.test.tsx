import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('duration anomalies', () => {
  it('marks the run that took far longer than usual in the run history', async () => {
    renderApp('/jobs/10')
    const history = await screen.findByRole('region', { name: 'Run history' })
    const marks = await within(history).findAllByText('Much longer')
    expect(marks).toHaveLength(1)
    expect(marks[0]!.closest('[title]')?.getAttribute('title')).toMatch(/^6\.\d× its usual 1\smin/)
  })

  it('sets which anomalies alert, in the job settings', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const select = await screen.findByRole('combobox', { name: 'Duration anomalies' })
    expect(select).toHaveValue('')
    await user.selectOptions(select, 'both')
    await waitFor(() => expect(screen.getByRole('combobox', { name: 'Duration anomalies' })).toHaveValue('both'))
    expect(await screen.findByText('Alert settings saved.')).toBeInTheDocument()
  })

  it('lets a channel take duration anomalies', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText('Duration anomalies'))
    expect(within(dialog).getByText(/Channels that take duration alerts get them too/)).toBeInTheDocument()
  })
})
