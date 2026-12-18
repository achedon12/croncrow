import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'

describe('agents', () => {
  it('creates a token, shows it once with the install command, and revokes tokens', async () => {
    const user = userEvent.setup()
    renderApp('/agents')
    await user.click((await screen.findAllByRole('button', { name: 'Create Token' }))[0]!)
    const form = await screen.findByRole('dialog', { name: 'Create Token' })
    await user.type(within(form).getByLabelText('Name'), 'Staging')
    await user.selectOptions(within(form).getByLabelText('Expires'), 'never')
    await user.click(within(form).getByRole('button', { name: 'Create Token' }))

    const created = await screen.findByRole('dialog', { name: 'Token created' })
    const token = within(created).getByTestId('enrollment-token').textContent!
    expect(token).toMatch(/^ccen_/)
    expect(within(created).getByTestId('install-command')).toHaveTextContent(`--token ${token}`)
    expect(db.state.tokens[0]).toMatchObject({ name: 'Staging', expires_at: null })
    await user.click(within(created).getByRole('button', { name: 'Done' }))

    await user.click(await screen.findByRole('button', { name: 'Revoke Staging' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Revoke Staging?' })
    await user.click(within(confirm).getByRole('button', { name: 'Revoke' }))
    await waitFor(() => expect(db.state.tokens[0]?.revoked).toBe(true))
  })
})

describe('notifications', () => {
  it('validates and creates a channel, then sends a test', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.selectOptions(within(dialog).getByLabelText('Type'), 'webhook')
    await user.type(within(dialog).getByLabelText('Name'), 'Hooks')
    await user.type(within(dialog).getByLabelText('URL'), 'not a url')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText('Enter a full URL, starting with https://')).toBeInTheDocument()
    expect(within(dialog).getByLabelText('URL')).toHaveFocus()

    await user.clear(within(dialog).getByLabelText('URL'))
    await user.type(within(dialog).getByLabelText('URL'), 'https://hooks.example.com/croncrow')
    await user.type(within(dialog).getByLabelText(/Signing secret/), 's3cret')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({ type: 'webhook', name: 'Hooks', config: { url: 'https://hooks.example.com/croncrow', secret: 's3cret' } })

    const row = (await screen.findByText('Hooks')).closest('li')!
    await user.click(within(row).getByRole('button', { name: 'Send Test' }))
    expect(await screen.findByText('Test notification sent to Hooks.')).toBeInTheDocument()
  })

  it('reports a failed test', async () => {
    server.use(http.post('/api/channels/:id/test', () => HttpResponse.json({ error: 'delivery failed' }, { status: 502 })))
    const user = userEvent.setup()
    renderApp('/notifications')
    const row = (await screen.findByText('Ops team')).closest('li')!
    await user.click(within(row).getByRole('button', { name: 'Send Test' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('The test failed')
  })

  it('keeps a masked secret when editing', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit Phone' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByText('Leave as is to keep the saved value.')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.name === 'Phone')?.config.token).toBe('••••')
  })

  it('warns that email needs SMTP when the server has none', async () => {
    db.state.settings.smtp_configured = false
    renderApp('/notifications')
    expect(await screen.findByText(/Email needs SMTP settings on the server/)).toBeInTheDocument()
  })
})

describe('settings', () => {
  it('saves server settings', async () => {
    const user = userEvent.setup()
    renderApp('/settings')
    const retention = await screen.findByLabelText(/Keep run history for/)
    await user.clear(retention)
    await user.type(retention, '90')
    const url = screen.getByLabelText('Public URL')
    await user.clear(url)
    await user.type(url, 'https://cron.example.org/')
    await user.click(within(screen.getByRole('region', { name: 'Server' })).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.settings).toMatchObject({ retention_days: 90, public_url: 'https://cron.example.org' }))
  })

  it('needs the current password and reports a wrong one', async () => {
    const user = userEvent.setup()
    renderApp('/settings')
    const account = await screen.findByRole('region', { name: 'Account' })
    await user.type(within(account).getByLabelText('New password'), 'a new password')
    await user.type(within(account).getByLabelText('Confirm new password'), 'a new password')
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    expect(within(account).getByText('Required.')).toBeInTheDocument()
    await user.type(within(account).getByLabelText('Current password'), 'not it at all')
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    expect(await within(account).findByText('The current password is wrong.')).toBeInTheDocument()
    await user.clear(within(account).getByLabelText('Current password'))
    await user.type(within(account).getByLabelText('Current password'), db.state.password)
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.password).toBe('a new password'))
  })
})

describe('hosts', () => {
  it('lists hosts and removes one after confirmation', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/hosts')
    await user.click(within((await screen.findAllByRole('table'))[0]!).getByRole('link', { name: 'pi-garage' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'pi-garage' })).toBeInTheDocument()
    expect(screen.getByText('Raspberry Pi OS 12 (bookworm)')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove Host' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Remove pi-garage?' })
    await user.click(within(confirm).getByRole('button', { name: 'Remove Host' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/hosts'))
    expect(db.state.deletedHosts).toEqual([4])
  })
})
