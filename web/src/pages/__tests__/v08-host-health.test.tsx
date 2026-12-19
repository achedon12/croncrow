import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('host health', () => {
  it('shows the latest report, the charts and the disk alert of a host', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/2')
    const panel = await screen.findByRole('region', { name: 'Health' })
    const disks = await within(panel).findByTestId('health-disks')
    expect(within(disks).getByText('/var/lib/postgresql')).toBeInTheDocument()
    expect(within(disks).getAllByRole('meter')).toHaveLength(2)
    // db-1's database disk is over its 90 % threshold.
    expect(within(panel).getAllByRole('status').some((s) => s.textContent?.includes('over 90% full'))).toBe(true)
    expect(within(panel).getByTestId('health-charts')).toBeInTheDocument()
    expect(within(panel).getByText('Disk space used')).toBeInTheDocument()
    expect(within(panel).getAllByText(/8 CPUs/).length).toBeGreaterThan(0)

    await user.click(within(panel).getByRole('radio', { name: '7 days' }))
    expect(within(panel).getByRole('radio', { name: '7 days' })).toBeChecked()

    const input = within(panel).getByLabelText('Alert when a disk is fuller than (%)')
    expect(input).toHaveValue(90)
    await user.clear(input)
    await user.type(input, '100')
    expect(within(panel).getByText('A whole number from 1 to 99.')).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, '95')
    const form = within(panel).getByRole('form', { name: 'Disk alert' })
    await user.click(within(form).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Disk alert set at 95%')).toBeInTheDocument()
    await waitFor(() => expect(within(panel).queryByText(/over 90% full/)).not.toBeInTheDocument())

    await user.click(within(within(panel).getByRole('form', { name: 'Disk alert' })).getByRole('button', { name: 'Turn off' }))
    expect(await screen.findByText('Disk alert turned off')).toBeInTheDocument()
    await waitFor(() => expect(within(panel).getByLabelText('Alert when a disk is fuller than (%)')).toHaveValue(null))
  })

  it('says when the agent is too old to report', async () => {
    renderApp('/hosts/4')
    const panel = await screen.findByRole('region', { name: 'Health' })
    expect(within(panel).getByTestId('health-empty')).toHaveTextContent('No health report yet')
    expect(within(panel).queryByRole('radio', { name: '7 days' })).not.toBeInTheDocument()
  })

  it('leaves the threshold to the team’s admins', async () => {
    db.state.role = 'viewer'
    renderApp('/hosts/2')
    const panel = await screen.findByRole('region', { name: 'Health' })
    await within(panel).findByTestId('health-disks')
    expect(within(panel).queryByLabelText('Alert when a disk is fuller than (%)')).not.toBeInTheDocument()
  })
})
