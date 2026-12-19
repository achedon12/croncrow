import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { appriseUrls, appriseUrlsProblem } from '../../lib/channels'

async function openNew(user: ReturnType<typeof userEvent.setup>) {
  renderApp('/notifications')
  await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
  const dialog = await screen.findByRole('dialog', { name: 'New channel' })
  await user.selectOptions(within(dialog).getByLabelText('Type'), 'apprise')
  return dialog
}

describe('Apprise channel', () => {
  it('splits and checks the service URLs', () => {
    expect(appriseUrls('mailto://a@example.com\n tgram://1:x/2, json://h.example.com')).toEqual([
      'mailto://a@example.com',
      'tgram://1:x/2',
      'json://h.example.com',
    ])
    expect(appriseUrlsProblem('json://h.example.com')).toBeNull()
    expect(appriseUrlsProblem('json://h.example.com\nnot-a-url')).toEqual({ invalid: 2 })
    expect(appriseUrlsProblem(Array.from({ length: 21 }, () => 'json://h.example.com').join('\n'))).toEqual({ tooMany: true })
  })

  it('creates a channel with a configuration key and a tag', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user)
    await user.type(within(dialog).getByLabelText('Name'), 'Everything')
    await user.type(within(dialog).getByLabelText('Apprise API server'), 'https://apprise.example.com')
    expect(within(dialog).getByRole('radio', { name: 'Saved on the server' })).toHaveAttribute('aria-checked', 'true')
    const key = within(dialog).getByLabelText('Configuration key')
    expect(key).toHaveAttribute('type', 'password')
    // Apprise's rule for keys.
    await user.type(key, 'ops/../admin')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Use 1 to 64 letters, digits, - or _.')).toBeInTheDocument()
    await user.clear(key)
    await user.type(key, 'croncrow_ops')
    await user.type(within(dialog).getByLabelText(/^Tag/), 'devops')
    await user.selectOptions(within(dialog).getByLabelText(/Message format/), 'markdown')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({
      type: 'apprise',
      name: 'Everything',
      config: { url: 'https://apprise.example.com', config_key: 'croncrow_ops', tag: 'devops', format: 'markdown' },
    })
    expect(await screen.findByText('apprise.example.com')).toBeInTheDocument()
  })

  it('sends only the chosen mode, with the service URLs checked', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user)
    await user.type(within(dialog).getByLabelText('Name'), 'Stateless')
    await user.type(within(dialog).getByLabelText('Apprise API server'), 'http://apprise.lan:8000')
    await user.type(within(dialog).getByLabelText('Configuration key'), 'left-behind')
    await user.click(within(dialog).getByRole('radio', { name: 'URLs in Croncrow' }))
    const urls = within(dialog).getByLabelText('Service URLs')
    await user.type(urls, 'mailto://u:p@example.com{enter}nope')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/URL 2 is not an Apprise URL/)).toBeInTheDocument()
    await user.clear(urls)
    await user.type(urls, 'mailto://u:p@example.com{enter}tgram://123:abc/456')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const saved = db.state.channels.at(-1)!
    expect(saved.config).toEqual({ url: 'http://apprise.lan:8000', urls: 'mailto://u:p@example.com\ntgram://123:abc/456' })
  })

  it('shows the saved URLs masked, keeps them, and asks for them again on another server', async () => {
    db.state.channels.push({
      id: 61,
      type: 'apprise',
      name: 'Relay',
      config: { url: 'https://apprise.example.com', urls: 'tgram://123:secret/456', username: 'cc', password: 'pw' },
      events: ['failure'],
      enabled: true,
    })
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit Relay' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByRole('radio', { name: 'URLs in Croncrow' })).toHaveAttribute('aria-checked', 'true')
    expect(within(dialog).getByLabelText('Service URLs')).toHaveValue('••••')
    expect(within(dialog).getByText('Saved. Leave as is to keep them, or replace them all.')).toBeInTheDocument()
    expect(within(dialog).getByLabelText(/^Password/)).toHaveValue('••••')
    expect(dialog.textContent).not.toContain('secret')

    const server = within(dialog).getByLabelText('Apprise API server')
    await user.clear(server)
    await user.type(server, 'http://apprise.example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/enter the configuration key, URLs, token and password again/)).toBeInTheDocument()
    expect(db.state.channels.find((c) => c.id === 61)?.config.url).toBe('https://apprise.example.com')

    await user.clear(server)
    await user.type(server, 'https://apprise.example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.id === 61)?.config).toEqual({
      url: 'https://apprise.example.com',
      urls: 'tgram://123:secret/456',
      username: 'cc',
      password: 'pw',
    })
  })

  it('sends a test notification', async () => {
    db.state.channels.push({
      id: 62,
      type: 'apprise',
      name: 'Pinger',
      config: { url: 'https://apprise.example.com', config_key: 'ops' },
      events: ['failure'],
      enabled: true,
    })
    const user = userEvent.setup()
    renderApp('/notifications')
    await screen.findByText('Pinger')
    await user.click(screen.getAllByRole('button', { name: 'Send Test' }).at(-1)!)
    expect(await screen.findByText('Test notification sent to Pinger.')).toBeInTheDocument()
  })
})
