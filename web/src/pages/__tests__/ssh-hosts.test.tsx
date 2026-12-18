import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { sshHostSeed } from '../../mocks/sshHosts'

const PENDING = 'SHA256:q3HfLx0w8VnT2mGkYc5bR9pZs7DjU4eAoN1iWv6tKlE'

describe('SSH hosts', () => {
  it('adds an SSH host with a generated key and shows its public key', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/hosts')
    await user.click(await screen.findByRole('button', { name: 'Add an SSH Host' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add an SSH Host' })
    await user.type(within(dialog).getByLabelText('Address'), 'backup.example.com')
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '10')
    expect(within(dialog).getByRole('radio', { name: 'Generate' })).toHaveAttribute('aria-checked', 'true')
    await user.click(within(dialog).getByRole('button', { name: 'Add Host' }))

    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/hosts\/\d+$/))
    const added = db.state.sshHosts!.at(-1)!
    expect(added).toMatchObject({ address: 'backup.example.com', port: 22, username: 'croncrow', interval_seconds: 600 })
    const panel = await screen.findByRole('region', { name: 'SSH connection' })
    expect((await within(panel).findByTestId('ssh-public-key'))).toHaveTextContent(/^ssh-ed25519 \S+ croncrow$/)
    expect(within(panel).getByText('Not reached yet')).toBeInTheDocument()
    expect(screen.getAllByText('SSH (agentless)').length).toBeGreaterThan(0)
  })

  it('checks the form before sending it', async () => {
    const user = userEvent.setup()
    renderApp('/hosts')
    await user.click(await screen.findByRole('button', { name: 'Add an SSH Host' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add an SSH Host' })
    await user.type(within(dialog).getByLabelText('Address'), 'bad host')
    await user.clear(within(dialog).getByLabelText('Account'))
    await user.type(within(dialog).getByLabelText('Account'), '-root')
    await user.click(within(dialog).getByRole('radio', { name: 'Paste' }))
    await user.type(within(dialog).getByLabelText('Private key'), 'not a key')
    await user.click(within(dialog).getByRole('button', { name: 'Add Host' }))
    expect(within(dialog).getByText('A host name or an IP address.')).toBeInTheDocument()
    expect(within(dialog).getByText('Letters, digits, . _ or -, 64 at most.')).toBeInTheDocument()
    expect(within(dialog).getByText(/Paste the whole private key/)).toBeInTheDocument()
    expect(db.state.sshHosts?.length ?? 1).toBe(1)
  })

  it('shows the server’s refusal of a metadata address', async () => {
    const user = userEvent.setup()
    renderApp('/hosts')
    await user.click(await screen.findByRole('button', { name: 'Add an SSH Host' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add an SSH Host' })
    await user.type(within(dialog).getByLabelText('Address'), '169.254.169.254')
    await user.click(within(dialog).getByRole('button', { name: 'Add Host' }))
    expect(await within(dialog).findByText(/this address is refused/)).toBeInTheDocument()
  })

  it('explains how to turn SSH hosts on without CRONCROW_SECRET_KEY', async () => {
    server.use(http.get('/api/ssh-hosts', () => HttpResponse.json({ error: 'SSH hosts need CRONCROW_SECRET_KEY' }, { status: 409 })))
    const user = userEvent.setup()
    renderApp('/hosts')
    await user.click(await screen.findByRole('button', { name: 'Add an SSH Host' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add an SSH Host' })
    expect(await within(dialog).findByText('SSH hosts are turned off on this server')).toBeInTheDocument()
    expect(within(dialog).getByText('openssl rand -base64 32')).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Add Host' })).toBeDisabled()
  })

  it('confirms the pending host key, then polls', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/701')
    const panel = await screen.findByRole('region', { name: 'SSH connection' })
    expect(await within(panel).findByText('Host key to confirm')).toBeInTheDocument()
    expect(within(panel).getByTestId('pending-host-key')).toHaveTextContent(PENDING)
    await user.click(within(panel).getByRole('button', { name: 'Confirm Host Key' }))
    expect(await within(panel).findByText('Polling')).toBeInTheDocument()
    expect(db.state.sshHosts![0]).toMatchObject({ host_key: PENDING, pending_host_key: '' })
    expect(within(panel).getByText(PENDING)).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Test Connection' }))
    expect(await within(panel).findByText(/Connection works/)).toBeInTheDocument()
  })

  it('stops on a changed host key until an admin confirms it', async () => {
    const user = userEvent.setup()
    const old = 'SHA256:oldoldoldoldoldoldoldoldoldoldoldoldoldoldo'
    db.state.sshHosts = sshHostSeed(new Date())
    Object.assign(db.state.sshHosts[0]!, { host_key: old, pending_host_key: PENDING, host_key_changed: true, last_success_at: new Date().toISOString() })
    renderApp('/hosts/701')
    const panel = await screen.findByRole('region', { name: 'SSH connection' })
    expect(await within(panel).findByRole('alert')).toHaveTextContent('The host key changed: polling is stopped')
    expect(within(panel).getAllByText(old).length).toBeGreaterThan(0)
    await user.click(within(panel).getByRole('button', { name: 'Confirm New Key' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Trust the new host key?' })
    expect(confirm).toHaveTextContent(PENDING)
    await user.click(within(confirm).getByRole('button', { name: 'Confirm New Key' }))
    await waitFor(() => expect(db.state.sshHosts![0]).toMatchObject({ host_key: PENDING, host_key_changed: false }))
  })

  it('lets viewers see an SSH host but no admin action', async () => {
    db.state.role = 'viewer'
    renderApp('/hosts/701')
    const panel = await screen.findByRole('region', { name: 'SSH connection' })
    expect((await within(panel).findByTestId('ssh-public-key'))).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Confirm Host Key' })).not.toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Test Connection' })).not.toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  })

  it('never shows a private key', async () => {
    const user = userEvent.setup()
    renderApp('/hosts')
    await user.click(await screen.findByRole('button', { name: 'Add an SSH Host' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add an SSH Host' })
    await user.type(within(dialog).getByLabelText('Address'), '10.0.0.8')
    await user.click(within(dialog).getByRole('radio', { name: 'Paste' }))
    await user.type(within(dialog).getByLabelText('Private key'), '-----BEGIN OPENSSH PRIVATE KEY-----{Enter}c2VjcmV0{Enter}-----END OPENSSH PRIVATE KEY-----')
    await user.click(within(dialog).getByRole('button', { name: 'Add Host' }))
    await screen.findByRole('region', { name: 'SSH connection' })
    expect(document.body).not.toHaveTextContent('c2VjcmV0')
    expect(JSON.stringify(db.state.sshHosts)).not.toContain('c2VjcmV0')
  })
})
