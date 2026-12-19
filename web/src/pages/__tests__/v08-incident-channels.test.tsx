import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

async function openNew(user: ReturnType<typeof userEvent.setup>, type: string) {
  renderApp('/notifications')
  await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
  const dialog = await screen.findByRole('dialog', { name: 'New channel' })
  await user.selectOptions(within(dialog).getByLabelText('Type'), type)
  return dialog
}

describe('PagerDuty and Opsgenie channels', () => {
  it('creates a PagerDuty channel in the EU region with a fixed severity', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user, 'pagerduty')
    expect(within(dialog).getByText(/This channel follows incidents/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'On-call')
    // The key is required.
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Required.')).toBeInTheDocument()

    const key = within(dialog).getByLabelText('Integration key')
    expect(key).toHaveAttribute('type', 'password')
    await user.type(key, 'R0ut1ngKeyR0ut1ngKeyR0ut1ngKey12')
    await user.selectOptions(within(dialog).getByLabelText(/Region/), 'eu')
    await user.selectOptions(within(dialog).getByLabelText(/Severity/), 'critical')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({
      type: 'pagerduty',
      name: 'On-call',
      config: { routing_key: 'R0ut1ngKeyR0ut1ngKeyR0ut1ngKey12', region: 'eu', severity: 'critical' },
    })
    expect(await screen.findByText('events.eu.pagerduty.com')).toBeInTheDocument()
  })

  it('creates an Opsgenie channel with the default region and priority', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user, 'opsgenie')
    await user.type(within(dialog).getByLabelText('Name'), 'Ops')
    expect(within(dialog).getByLabelText(/Region/)).toHaveValue('')
    expect(within(dialog).getByLabelText(/Priority/)).toHaveValue('')
    await user.type(within(dialog).getByLabelText('API key'), '0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({ type: 'opsgenie', config: { api_key: '0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0' } })
    expect(db.state.channels.at(-1)?.config.region).toBeUndefined()
  })

  it('shows the saved key masked and keeps it when editing', async () => {
    db.state.channels.push({
      id: 60,
      type: 'opsgenie',
      name: 'Genie',
      config: { api_key: '0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0', region: 'eu', priority: 'P1' },
      events: ['failure'],
      enabled: true,
    })
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit Genie' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByLabelText('API key')).toHaveValue('••••')
    expect(within(dialog).getByLabelText(/Region/)).toHaveValue('eu')
    expect(within(dialog).getByLabelText(/Priority/)).toHaveValue('P1')
    await user.selectOptions(within(dialog).getByLabelText(/Priority/), 'P3')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.id === 60)?.config).toEqual({
      api_key: '0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0',
      region: 'eu',
      priority: 'P3',
    })
  })
})
