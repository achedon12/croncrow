import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { parseBaseURL, parseRepo } from '../../lib/gitea'

const TOKEN = 'a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8QrSt'

describe('parseBaseURL', () => {
  it('accepts an https forge and refuses the rest', () => {
    expect(parseBaseURL('https://codeberg.org/')).toBe('https://codeberg.org')
    expect(parseBaseURL(' https://Git.Example.com/forge ')).toBe('https://git.example.com/forge')
    expect(parseBaseURL('http://git.example.com')).toBeNull()
    expect(parseBaseURL('https://user:pw@git.example.com')).toBeNull()
    expect(parseBaseURL('https://git.example.com/api/v1')).toBeNull()
    expect(parseBaseURL('https://git.example.com/?a=1')).toBeNull()
    expect(parseBaseURL('git.example.com')).toBeNull()
  })
})

describe('parseRepo', () => {
  it('reads owner/name or an address, and the forge of another address', () => {
    expect(parseRepo('acme/backups', 'https://codeberg.org')).toEqual({ owner: 'acme', name: 'backups' })
    expect(parseRepo('https://codeberg.org/acme/backups.git', 'https://codeberg.org')).toEqual({ owner: 'acme', name: 'backups' })
    expect(parseRepo('https://codeberg.org/acme/backups/actions', 'https://codeberg.org')).toEqual({ owner: 'acme', name: 'backups' })
    expect(parseRepo('https://git.acme.dev/ops/cron', 'https://codeberg.org')).toEqual({ owner: 'ops', name: 'cron', base: 'https://git.acme.dev' })
    expect(parseRepo('acme', 'https://codeberg.org')).toBeNull()
    expect(parseRepo('acme/a/b', 'https://codeberg.org')).toBeNull()
    expect(parseRepo('acme/..', 'https://codeberg.org')).toBeNull()
    expect(parseRepo('http://git.acme.dev/ops/cron', 'https://codeberg.org')).toBeNull()
  })
})

describe('Gitea repositories', () => {
  it('lists the seeded repository with its status', async () => {
    renderApp('/gitea')
    const row = await screen.findByTestId('gitea-repo-986')
    expect(within(row).getByRole('link', { name: 'codeberg.org/acme/website(opens on Forgejo)' })).toHaveAttribute('rel', 'noopener noreferrer')
    expect(within(row).getByText('Polling')).toBeInTheDocument()
    expect(within(row).getByText('2 scheduled workflow crons')).toBeInTheDocument()
    expect(within(row).getByText('…9f3c')).toBeInTheDocument()
    expect(within(row).getByText('main')).toBeInTheDocument()
  })

  it('adds a repository, the token kept out of the page', async () => {
    const user = userEvent.setup()
    renderApp('/gitea')
    await user.click(await screen.findByRole('button', { name: 'Add a Repository' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Repository' })
    await user.type(within(dialog).getByLabelText('Forge address'), 'https://git.acme.dev')
    await user.selectOptions(within(dialog).getByLabelText('Forge'), 'forgejo')
    await user.type(within(dialog).getByLabelText('Repository'), 'ops/cron')
    const token = within(dialog).getByLabelText('Access token')
    expect(token).toHaveAttribute('type', 'password')
    await user.type(token, TOKEN)
    await user.click(within(dialog).getByRole('button', { name: 'Add Repository' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const added = db.state.giteaRepos!.at(-1)!
    expect(added).toMatchObject({ base_url: 'https://git.acme.dev', flavour: 'forgejo', full_name: 'ops/cron', label: 'git.acme.dev/ops/cron', token_hint: '…QrSt' })
    expect(JSON.stringify(db.state)).not.toContain(TOKEN)
    const row = await screen.findByTestId(`gitea-repo-${added.id}`)
    expect(within(row).getByText('Waiting')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Test Access' }))
    expect(await within(row).findByText(/The test failed: not found \(404\)/)).toBeInTheDocument()
  })

  it('checks the form before sending it', async () => {
    const user = userEvent.setup()
    renderApp('/gitea')
    await user.click(await screen.findByRole('button', { name: 'Add a Repository' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Repository' })
    await user.type(within(dialog).getByLabelText('Forge address'), 'http://10.0.0.5')
    await user.type(within(dialog).getByLabelText('Repository'), 'acme')
    await user.type(within(dialog).getByLabelText('Access token'), 'not a token')
    await user.click(within(dialog).getByRole('button', { name: 'Add Repository' }))
    expect(within(dialog).getByText(/An https address such as/)).toBeInTheDocument()
    expect(within(dialog).getByText(/Write it as owner\/name/)).toBeInTheDocument()
    expect(within(dialog).getByText(/does not look like an access token/)).toBeInTheDocument()
    expect(db.state.giteaRepos).toHaveLength(1)
  })

  it('keeps the token on edit, and asks for a new one for another forge', async () => {
    const user = userEvent.setup()
    renderApp('/gitea')
    const row = await screen.findByTestId('gitea-repo-986')
    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    let dialog = await screen.findByRole('dialog', { name: 'Edit Repository' })
    expect(within(dialog).getByText('Leave empty to keep the current token (…9f3c).')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '15')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.giteaRepos![0]).toMatchObject({ interval_seconds: 900, token_hint: '…9f3c' }))

    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    dialog = await screen.findByRole('dialog', { name: 'Edit Repository' })
    const base = within(dialog).getByLabelText('Forge address')
    await user.clear(base)
    await user.type(base, 'https://evil.example')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText(/Another forge or repository needs a new token/)).toBeInTheDocument()
    expect(db.state.giteaRepos![0]!.base_url).toBe('https://codeberg.org')
  })

  it('refuses a move without a token on the server side too', async () => {
    const response = await fetch('/api/gitea/repos/986', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
      body: JSON.stringify({ owner: 'other' }),
    })
    expect(response.status).toBe(400)
    expect(db.state.giteaRepos?.[0]?.owner ?? 'acme').toBe('acme')
  })

  it('removes a repository and its jobs', async () => {
    const user = userEvent.setup()
    renderApp('/gitea')
    const row = await screen.findByTestId('gitea-repo-986')
    await user.click(within(row).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove codeberg.org/acme/website?' })
    expect(within(dialog).getByText(/Its 2 jobs, with their runs and alerts, are deleted. The repository on Forgejo/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('No repository yet')).toBeInTheDocument()
    expect(db.jobs().some((j) => j.type === 'gitea')).toBe(false)
  })

  it('explains how to turn Gitea repositories on without CRONCROW_SECRET_KEY', async () => {
    server.use(http.get('/api/gitea/repos', () => HttpResponse.json({ error: 'Gitea repositories need CRONCROW_SECRET_KEY' }, { status: 409 })))
    renderApp('/gitea')
    expect(await screen.findByText('Gitea and Forgejo repositories are turned off')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a Repository' })).not.toBeInTheDocument()
  })

  it('shows no management buttons to a viewer of the repository’s team', async () => {
    server.use(
      http.get('/api/session', () =>
        HttpResponse.json({
          id: 1,
          email: db.state.email,
          role: 'viewer',
          csrf_token: db.state.csrf,
          has_password: true,
          teams: [{ id: 1, name: 'Default', role: 'viewer' }],
        }),
      ),
    )
    renderApp('/gitea')
    const row = await screen.findByTestId('gitea-repo-986')
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: 'Test Access' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a Repository' })).not.toBeInTheDocument()
  })
})

describe('Gitea jobs', () => {
  it('shows a workflow job with its repository and links each run to the forge', async () => {
    renderApp('/jobs/990')
    const panel = await screen.findByRole('region', { name: 'Workflow' })
    expect(within(panel).getByRole('link', { name: 'codeberg.org/acme/website' })).toHaveAttribute('href', '/gitea')
    const file = within(panel).getByRole('link', { name: /\.forgejo\/workflows\/links\.yml/ })
    expect(file).toHaveAttribute('href', 'https://codeberg.org/acme/website/src/branch/main/.forgejo/workflows/links.yml')
    expect(file).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.queryByRole('region', { name: 'Command' })).not.toBeInTheDocument()

    const link = await screen.findByRole('link', { name: /Open the run on Forgejo/ })
    expect(link).toHaveAttribute('href', expect.stringMatching(/^https:\/\/codeberg\.org\/acme\/website\/actions\/runs\/\d+$/))
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getByText('Forgejo keeps the logs of this run: open it on Forgejo.')).toBeInTheDocument()
  })

  it('lists Gitea jobs under their type filter', async () => {
    renderApp('/jobs?type=gitea')
    expect((await screen.findAllByText('acme/website: Check links')).length).toBeGreaterThan(0)
    expect(screen.queryByText('acme/platform: Nightly database dump')).not.toBeInTheDocument()
  })
})
