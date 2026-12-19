import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { mockPasswordHash } from '../../mocks/db'
import { DEMO_ACCOUNT } from '../../mocks/fixtures'

describe('agents', () => {
  it('creates a token, shows it once with the install command, and revokes tokens', async () => {
    const user = userEvent.setup()
    renderApp('/agents')
    await user.click((await screen.findAllByRole('button', { name: 'Create Token' }))[0]!)
    const form = await screen.findByRole('dialog', { name: 'Create Token' })
    expect(within(form).getByLabelText('Expires')).toHaveValue('1')
    expect(within(form).getByRole('radio', { name: 'Single use' })).toBeChecked()
    await user.type(within(form).getByLabelText('Name'), 'Staging')
    await user.click(within(form).getByRole('radio', { name: 'Several servers' }))
    const uses = within(form).getByLabelText('Number of servers')
    await user.clear(uses)
    await user.type(uses, '1')
    await user.click(within(form).getByRole('button', { name: 'Create Token' }))
    expect(within(form).getByText('Between 2 and 1000.')).toBeInTheDocument()
    await user.clear(uses)
    await user.type(uses, '3')
    await user.selectOptions(within(form).getByLabelText('Expires'), '168')
    await user.click(within(form).getByRole('button', { name: 'Create Token' }))

    const created = await screen.findByRole('dialog', { name: 'Token created' })
    const token = within(created).getByTestId('enrollment-token').textContent!
    expect(token).toMatch(/^ccen_/)
    expect(within(created).getByTestId('install-command')).toHaveTextContent(
      `curl -fsSL 'https://croncrow.example.com/install.sh' | CRONCROW_TOKEN='${token}' sudo --preserve-env=CRONCROW_TOKEN sh -s -- --server 'https://croncrow.example.com'`,
    )
    expect(db.state.tokens[0]).toMatchObject({ name: 'Staging', uses: 3 })
    expect(db.state.tokens[0]?.expires_at).not.toBeNull()
    await user.click(within(created).getByRole('button', { name: 'Done' }))

    expect(await screen.findByText('0 of 3')).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Revoke Staging' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Revoke Staging?' })
    await user.click(within(confirm).getByRole('button', { name: 'Revoke' }))
    await waitFor(() => expect(db.state.tokens[0]?.revoked).toBe(true))
  })

  it('opens the form straight away from an empty state link', async () => {
    renderApp('/agents?create=1')
    expect(await screen.findByRole('dialog', { name: 'Create Token' })).toBeInTheDocument()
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

  it('shows a masked webhook URL and keeps it unless it is changed', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    expect(await screen.findByText('discord.com/api/webhooks/1311/••••')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Edit #infra-alerts' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByLabelText('URL')).toHaveValue('https://discord.com/api/webhooks/1311/••••')
    expect(within(dialog).getByText('Leave unchanged to keep the current URL.')).toBeInTheDocument()
    let sent: Record<string, unknown> | undefined
    server.events.on('request:start', async ({ request }) => {
      if (request.method === 'PUT') sent = (await request.clone().json()) as Record<string, unknown>
    })
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect((sent?.config as Record<string, string>).url).toBeUndefined()
    expect(db.state.channels.find((c) => c.id === 2)?.config.url).toBe('https://discord.com/api/webhooks/1311/x8Jd2QmZp4')
    server.events.removeAllListeners()

    await user.click(screen.getByRole('button', { name: 'Edit #infra-alerts' }))
    const again = await screen.findByRole('dialog', { name: 'Edit channel' })
    await user.clear(within(again).getByLabelText('URL'))
    await user.type(within(again).getByLabelText('URL'), 'https://discord.com/api/webhooks/42/abc')
    await user.click(within(again).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.channels.find((c) => c.id === 2)?.config.url).toBe('https://discord.com/api/webhooks/42/abc'))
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
    renderApp('/settings?tab=server')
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
    const { router } = renderApp('/settings')
    await user.click(await screen.findByRole('tab', { name: 'Account' }))
    expect(router.state.location.search).toBe('?tab=account')
    const account = await screen.findByRole('region', { name: 'Account' })
    await user.type(within(account).getByLabelText('New password'), 'a new password')
    await user.type(within(account).getByLabelText('Confirm new password'), 'a new password')
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    expect(within(account).getByText('Required.')).toBeInTheDocument()
    await user.type(within(account).getByLabelText('Current password'), 'not it at all')
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    expect(await within(account).findByText('The current password is wrong.')).toBeInTheDocument()
    await user.clear(within(account).getByLabelText('Current password'))
    await user.type(within(account).getByLabelText('Current password'), DEMO_ACCOUNT.password)
    await user.click(within(account).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.passwordHash).toBe(mockPasswordHash('a new password')))
  })
})

describe('appearance', () => {
  it('switches theme, mode and language, and remembers them', async () => {
    const user = userEvent.setup()
    renderApp('/settings')
    await user.click(await screen.findByRole('radio', { name: /Forest/ }))
    expect(document.documentElement.dataset.theme).toBe('forest')
    expect(localStorage.getItem('croncrow.theme')).toBe('forest')
    await user.click(screen.getByRole('radio', { name: 'Dark' }))
    expect(document.documentElement.dataset.mode).toBe('dark')
    expect(localStorage.getItem('croncrow.mode')).toBe('dark')
    await user.selectOptions(screen.getByRole('combobox', { name: 'Language' }), 'de')
    expect(await screen.findByRole('heading', { level: 1, name: 'Einstellungen' })).toBeInTheDocument()
    expect(localStorage.getItem('croncrow.locale')).toBe('de')
  })
})

describe('hosts', () => {
  it('lists hosts and removes one after confirmation', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/hosts')
    await user.click(await screen.findByRole('link', { name: 'pi-garage' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'pi-garage' })).toBeInTheDocument()
    expect(screen.getByText('Raspberry Pi OS 12 (bookworm)')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove Host' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Remove pi-garage?' })
    await user.click(within(confirm).getByRole('button', { name: 'Remove Host' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/hosts'))
    expect(db.state.deletedHosts).toEqual([4])
  })
})
