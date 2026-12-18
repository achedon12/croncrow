import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { secretRef } from '../../mocks/v05cli'

describe('API token scopes', () => {
  it('creates a token with an extra scope and shows the scopes and the owner', async () => {
    let sent: unknown = null
    server.events.on('request:start', async ({ request }) => {
      if (request.method === 'POST' && new URL(request.url).pathname === '/api/api-tokens') sent = await request.clone().json()
    })
    const user = userEvent.setup()
    renderApp('/settings?tab=tokens')
    await user.click(await screen.findByRole('button', { name: 'Create Token' }))
    const dialog = await screen.findByRole('dialog', { name: 'Create Token' })
    await user.type(within(dialog).getByLabelText('Name'), 'Pager')
    expect(within(dialog).getByRole('checkbox', { name: 'Configuration as code' })).not.toBeChecked()
    await user.click(within(dialog).getByRole('checkbox', { name: 'Acknowledge incidents' }))
    await user.click(within(dialog).getByRole('button', { name: 'Create Token' }))
    await user.click(within(await screen.findByRole('dialog', { name: 'Token created' })).getByRole('button', { name: 'Done' }))
    expect(sent).toEqual({ name: 'Pager', scopes: ['incidents:ack'] })
    expect(db.state.apiTokens.at(-1)).toMatchObject({ name: 'Pager', scopes: ['read', 'incidents:ack'] })

    const row = (await screen.findByText('Pager')).closest('li')!
    expect(within(row).getByText('Read')).toBeInTheDocument()
    expect(within(row).getByText('Acknowledge incidents')).toBeInTheDocument()
    expect(within(row).getByText(/^Created by /)).toBeInTheDocument()
  })

  it('shows tokens from before scopes as read-only', async () => {
    db.state.apiTokens.push({ id: 900, name: 'Old', prefix: 'ccro_abcd', created_at: new Date().toISOString(), last_used_at: null })
    renderApp('/settings?tab=tokens')
    const row = (await screen.findByText('Old')).closest('li')!
    expect(within(row).getByText('Read')).toBeInTheDocument()
    expect(within(row).queryByText(/^Created by /)).not.toBeInTheDocument()
  })

  it('names the token a change was made with in the audit log', async () => {
    db.state.audit.unshift({
      id: 9999,
      at: new Date().toISOString(),
      user_id: 1,
      actor: 'admin@example.com',
      action: 'config.import',
      target_type: 'config',
      target_id: null,
      target: 'configuration',
      details: 'mode: merge; created 1',
      ip: '203.0.113.9',
      api_token: 'deploy',
    })
    renderApp('/audit')
    const table = await screen.findByRole('table', { name: 'Audit log' })
    expect(within(table).getByText('with the API token deploy')).toBeInTheDocument()
  })
})

describe('Teams and Mattermost channels', () => {
  it('creates a Teams channel with a message template and masks its URL', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.selectOptions(within(dialog).getByLabelText('Type'), 'teams')
    expect(within(dialog).getByText(/Office 365 connector URLs are retired/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'Ops Teams')
    await user.type(within(dialog).getByLabelText('URL'), 'https://prod.westeurope.logic.azure.com/workflows/abc/triggers/manual/paths/invoke?sig=s3cret')
    await user.click(within(dialog).getByLabelText(/Message template/))
    await user.paste('{{.title}} on {{.hostname}}')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({
      type: 'teams',
      name: 'Ops Teams',
      config: { url: 'https://prod.westeurope.logic.azure.com/workflows/abc/triggers/manual/paths/invoke?sig=s3cret', template: '{{.title}} on {{.hostname}}' },
    })
    const row = (await screen.findByText('Ops Teams')).closest('li')!
    expect(row.textContent).not.toContain('s3cret')
  })

  it('creates a Mattermost channel with a channel override and keeps its URL on edit', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    let dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.selectOptions(within(dialog).getByLabelText('Type'), 'mattermost')
    await user.type(within(dialog).getByLabelText('Name'), 'MM')
    await user.type(within(dialog).getByLabelText('URL'), 'https://mm.example.com/hooks/xyzsecret')
    await user.type(within(dialog).getByLabelText(/Channel/), 'ops-alerts')
    await user.type(within(dialog).getByLabelText(/Username/), 'Croncrow')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)!.config).toEqual({ url: 'https://mm.example.com/hooks/xyzsecret', channel: 'ops-alerts', username: 'Croncrow' })

    await user.click(await screen.findByRole('button', { name: 'Edit MM' }))
    dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByLabelText('URL')).toHaveValue('https://mm.example.com/••••')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)!.config.url).toBe('https://mm.example.com/hooks/xyzsecret')
  })
})

describe('configuration as code', () => {
  it('offers the export, shows the changes of a file and applies them after confirmation', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=configuration')
    const panel = await screen.findByRole('region', { name: 'Configuration' })
    expect(within(panel).getByRole('link', { name: 'Export' })).toHaveAttribute('href', '/api/config/export')

    const existing = db.state.channels[0]!.name
    await user.click(within(panel).getByLabelText('Configuration file'))
    await user.paste(`version: 1\nchannels:\n  - name: ${existing}\n  - name: Chat ops\n    type: slack\n    config:\n      url: '${secretRef('Chat ops', 'url')}'\n`)
    await user.click(within(panel).getByRole('checkbox', { name: /Also delete/ }))
    expect(within(panel).getByText(/objects it doesn’t list are deleted/)).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Show Changes' }))
    const changes = await within(panel).findByRole('list', { name: 'Changes' })
    expect(within(changes).getByText('Chat ops')).toBeInTheDocument()
    expect(within(panel).getByTestId('config-summary')).toHaveTextContent(/^1 to create, 0 to update, \d+ to delete, 1 unchanged\.$/)
    const before = db.state.channels.length
    const deleted = before - 1

    await user.click(within(panel).getByRole('button', { name: 'Apply' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Apply this configuration?' })
    expect(confirm).toHaveTextContent(`1 created, 0 updated, ${deleted} deleted`)
    await user.click(within(confirm).getByRole('button', { name: 'Apply' }))
    await waitFor(() => expect(db.state.channels.map((c) => c.name)).toEqual([existing, 'Chat ops']))
    expect(await screen.findByText(`Configuration applied: 1 created, 0 updated, ${deleted} deleted.`)).toBeInTheDocument()
  })

  it('lists every problem of a refused file and applies nothing', async () => {
    server.use(
      http.post('/api/config/import', () =>
        HttpResponse.json(
          { error: 'channels[1] (x): url must be an http(s) URL', problems: ['channels[1] (x): url must be an http(s) URL', 'escalations[1] (p): no such channel'] },
          { status: 400 },
        ),
      ),
    )
    const user = userEvent.setup()
    renderApp('/settings?tab=configuration')
    const panel = await screen.findByRole('region', { name: 'Configuration' })
    await user.click(within(panel).getByLabelText('Configuration file'))
    await user.paste('version: 1\n')
    await user.click(within(panel).getByRole('button', { name: 'Show Changes' }))
    const alert = await within(panel).findByRole('alert')
    expect(alert).toHaveTextContent('The file can’t be applied')
    expect(within(alert).getAllByRole('listitem')).toHaveLength(2)
    expect(within(panel).queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()
  })

  it('says when the server already matches the file', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=configuration')
    const panel = await screen.findByRole('region', { name: 'Configuration' })
    await user.click(within(panel).getByLabelText('Configuration file'))
    await user.paste('version: 1\n')
    await user.click(within(panel).getByRole('button', { name: 'Show Changes' }))
    expect(await within(panel).findByText('The server already matches this file.')).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Apply' })).not.toBeInTheDocument()
  })

  it('is hidden from viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/settings?tab=configuration')
    expect(await screen.findByRole('tab', { name: 'Appearance' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Configuration' })).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Configuration' })).not.toBeInTheDocument()
  })
})
