import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('Export to Loki and syslog', () => {
  it('lists the destinations with their delivery status', async () => {
    renderApp('/settings?tab=export')
    expect(await screen.findByRole('heading', { name: 'Export to Loki and syslog' })).toBeInTheDocument()
    expect(await screen.findByText('Grafana Cloud')).toBeInTheDocument()
    expect(screen.getByText('https://logs-prod-012.grafana.net')).toBeInTheDocument()
    expect(screen.getByText('Delivering')).toBeInTheDocument()
    const siem = screen.getByText('SIEM (syslog)').closest('li')!
    expect(within(siem).getByText('Failing')).toBeInTheDocument()
    expect(within(siem).getByText('tls://siem.example.com:6514')).toBeInTheDocument()
    expect(within(siem).getByText(/i\/o timeout/)).toBeInTheDocument()
    expect(within(siem).getByText('12')).toBeInTheDocument()
  })

  it('adds a Loki, refuses a private address, keeps the token for its URL only', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=export')
    await user.click(await screen.findByRole('button', { name: 'Add a destination' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a destination' })
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findAllByText('Required.')).toHaveLength(2)
    await user.type(within(dialog).getByLabelText('Name'), 'Ops Loki')
    await user.type(within(dialog).getByLabelText('Loki URL'), 'https://10.0.0.5:3100')
    await user.selectOptions(within(dialog).getByLabelText('Authentication'), 'bearer')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/it is only ever sent to the URL/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Token'), 'glc_secret')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/CRONCROW_EXPORT_ALLOW_PRIVATE/)).toBeInTheDocument()
    const url = within(dialog).getByLabelText('Loki URL')
    await user.clear(url)
    await user.type(url, 'https://loki.example.com')
    await user.click(within(dialog).getByRole('checkbox', { name: 'Audit log' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Ops Loki added')).toBeInTheDocument()
    const created = db.state.exportDestinations?.find((d) => d.name === 'Ops Loki')
    expect(created).toMatchObject({ auth: 'bearer', kinds: ['audit'], url: 'https://loki.example.com' })
    expect(JSON.stringify(db.state.exportDestinations)).not.toContain('glc_secret')
    expect(db.state.audit[0]).toMatchObject({ action: 'export_destination.create', target: 'Ops Loki' })

    // Another URL needs the token again.
    await user.click(await screen.findByRole('button', { name: 'Edit Ops Loki' }))
    const edit = await screen.findByRole('dialog', { name: 'Edit Ops Loki' })
    expect(within(edit).getByText(/Leave empty to keep it/)).toBeInTheDocument()
    const editUrl = within(edit).getByLabelText('Loki URL')
    await user.clear(editUrl)
    await user.type(editUrl, 'https://other.example.com')
    expect(within(edit).getByText(/A new URL needs the password or token again/)).toBeInTheDocument()
    await user.click(within(edit).getByRole('button', { name: 'Save' }))
    expect(await within(edit).findByText(/it is only ever sent to the URL/)).toBeInTheDocument()
    await user.click(within(edit).getByRole('button', { name: 'Cancel' }))
  })

  it('adds a syslog collector limited to a team, tests and deletes it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=export')
    await user.click(await screen.findByRole('button', { name: 'Add a destination' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a destination' })
    await user.type(within(dialog).getByLabelText('Name'), 'rsyslog')
    await user.click(within(dialog).getByRole('radio', { name: 'Syslog' }))
    await user.type(within(dialog).getByLabelText('Collector address'), 'logs.example.com:6514')
    await user.selectOptions(within(dialog).getByLabelText('Transport'), 'tls')
    expect(within(dialog).getByLabelText(/Certificate authority/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('switch', { name: 'Only some teams' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Choose at least one team.')).toBeInTheDocument()
    const team = db.state.teams[0]!
    await user.click(within(dialog).getByRole('checkbox', { name: team.name }))
    await user.click(within(dialog).getByRole('checkbox', { name: 'Failed' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('rsyslog added')).toBeInTheDocument()
    expect(db.state.exportDestinations?.find((d) => d.name === 'rsyslog')).toMatchObject({
      type: 'syslog',
      transport: 'tls',
      team_filter: true,
      teams: [team.id],
      statuses: ['failed'],
      facility: 16,
    })

    await user.click(await screen.findByRole('button', { name: 'Send a test event to rsyslog' }))
    expect(await screen.findByText('Test event sent to rsyslog.')).toBeInTheDocument()
    expect(db.state.audit[0]).toMatchObject({ action: 'export_destination.test', target: 'rsyslog' })

    await user.click(screen.getByRole('button', { name: 'Delete rsyslog' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('Destination deleted')).toBeInTheDocument()
    await waitFor(() => expect(db.state.exportDestinations?.some((d) => d.name === 'rsyslog')).toBe(false))
  })

  it('hides the tab from members', async () => {
    db.state.role = 'viewer'
    renderApp('/settings?tab=export')
    expect(await screen.findByRole('tab', { name: 'Appearance' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Export' })).not.toBeInTheDocument()
  })
})
