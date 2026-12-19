import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { parseRepository } from '../../lib/github'

const TOKEN = 'github_pat_11ABCDEFG0abcdefghijklmnopqrstuv'

describe('parseRepository', () => {
  it('reads owner/name, a URL or an SSH address', () => {
    expect(parseRepository('acme/backups')).toEqual({ owner: 'acme', name: 'backups' })
    expect(parseRepository(' https://github.com/acme/backups.git/ ')).toEqual({ owner: 'acme', name: 'backups' })
    expect(parseRepository('git@github.com:acme/site.io.git')).toEqual({ owner: 'acme', name: 'site.io' })
    expect(parseRepository('acme')).toBeNull()
    expect(parseRepository('acme/backups/tree/main')).toBeNull()
    expect(parseRepository('-acme/backups')).toBeNull()
    expect(parseRepository('acme/..')).toBeNull()
  })
})

describe('GitHub repositories', () => {
  it('lists the seeded repository with its status', async () => {
    renderApp('/github')
    const row = await screen.findByTestId('github-repo-951')
    expect(within(row).getByRole('link', { name: /acme\/backups/ })).toHaveAttribute('rel', 'noopener noreferrer')
    expect(within(row).getByText('Polling')).toBeInTheDocument()
    expect(within(row).getByText('2 scheduled workflows')).toBeInTheDocument()
    expect(within(row).getByText('github_pat_…x7Qe')).toBeInTheDocument()
    expect(within(row).getByText('4,873 this hour')).toBeInTheDocument()
  })

  it('adds a repository from its URL, the token kept out of the page', async () => {
    const user = userEvent.setup()
    renderApp('/github')
    await user.click(await screen.findByRole('button', { name: 'Add a Repository' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Repository' })
    await user.type(within(dialog).getByLabelText('Repository'), 'https://github.com/acme/site.git')
    const token = within(dialog).getByLabelText('Access token')
    expect(token).toHaveAttribute('type', 'password')
    await user.type(token, TOKEN)
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '10')
    await user.click(within(dialog).getByRole('button', { name: 'Add Repository' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const added = db.state.githubRepos!.at(-1)!
    expect(added).toMatchObject({ owner: 'acme', name: 'site', interval_seconds: 600, token_hint: 'github_pat_…stuv' })
    expect(JSON.stringify(db.state)).not.toContain(TOKEN)
    const row = await screen.findByTestId(`github-repo-${added.id}`)
    expect(within(row).getByText('Waiting')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Test Access' }))
    expect(await within(row).findByText(/The test failed: not found \(404\)/)).toBeInTheDocument()
  })

  it('checks the form before sending it', async () => {
    const user = userEvent.setup()
    renderApp('/github')
    await user.click(await screen.findByRole('button', { name: 'Add a Repository' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Repository' })
    await user.type(within(dialog).getByLabelText('Repository'), 'acme')
    await user.type(within(dialog).getByLabelText('Access token'), 'not a token')
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '1')
    await user.click(within(dialog).getByRole('button', { name: 'Add Repository' }))
    expect(within(dialog).getByText(/Write it as owner\/name/)).toBeInTheDocument()
    expect(within(dialog).getByText(/does not look like a GitHub token/)).toBeInTheDocument()
    expect(within(dialog).getByText('Between 2 and 60.')).toBeInTheDocument()
    expect(db.state.githubRepos).toHaveLength(1)
  })

  it('keeps the token on edit, and asks for a new one for another repository', async () => {
    const user = userEvent.setup()
    renderApp('/github')
    const row = await screen.findByTestId('github-repo-951')
    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    let dialog = await screen.findByRole('dialog', { name: 'Edit Repository' })
    expect(within(dialog).getByText('Leave empty to keep the current token (github_pat_…x7Qe).')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '15')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.githubRepos![0]).toMatchObject({ interval_seconds: 900, token_hint: 'github_pat_…x7Qe' }))

    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    dialog = await screen.findByRole('dialog', { name: 'Edit Repository' })
    const repository = within(dialog).getByLabelText('Repository')
    await user.clear(repository)
    await user.type(repository, 'acme/payroll')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText(/Another repository needs a new token/)).toBeInTheDocument()
    expect(db.state.githubRepos![0]!.full_name).toBe('acme/backups')
  })

  it('removes a repository and its jobs', async () => {
    const user = userEvent.setup()
    renderApp('/github')
    const row = await screen.findByTestId('github-repo-951')
    await user.click(within(row).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove acme/backups?' })
    expect(within(dialog).getByText(/Its 2 jobs, with their runs and alerts, are deleted/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('No repository yet')).toBeInTheDocument()
    expect(db.jobs().some((j) => j.type === 'github')).toBe(false)
  })

  it('explains how to turn GitHub repositories on without CRONCROW_SECRET_KEY', async () => {
    server.use(http.get('/api/github/repos', () => HttpResponse.json({ error: 'GitHub repositories need CRONCROW_SECRET_KEY' }, { status: 409 })))
    renderApp('/github')
    expect(await screen.findByText('GitHub repositories are turned off')).toBeInTheDocument()
    expect(screen.getByText('openssl rand -base64 32')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a Repository' })).not.toBeInTheDocument()
  })

  it('offers a team picker to an admin of several teams', async () => {
    server.use(
      http.get('/api/session', () =>
        HttpResponse.json({
          id: 1,
          email: db.state.email,
          role: 'editor',
          csrf_token: db.state.csrf,
          has_password: true,
          teams: [
            { id: 1, name: 'Default', role: 'viewer' },
            { id: 2, name: 'Ops', role: 'admin' },
            { id: 3, name: 'Data', role: 'admin' },
          ],
        }),
      ),
    )
    const user = userEvent.setup()
    renderApp('/github')
    // The seeded repository is the Default team's: this account only reads it.
    const row = await screen.findByTestId('github-repo-951')
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Add a Repository' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Repository' })
    const team = within(dialog).getByLabelText('Team')
    expect(within(team).getAllByRole('option').map((o) => o.textContent)).toEqual(['Ops', 'Data'])
    await user.selectOptions(team, 'Data')
    await user.type(within(dialog).getByLabelText('Repository'), 'acme/warehouse')
    await user.type(within(dialog).getByLabelText('Access token'), TOKEN)
    await user.click(within(dialog).getByRole('button', { name: 'Add Repository' }))
    await waitFor(() => expect(db.state.githubRepos!.at(-1)).toMatchObject({ full_name: 'acme/warehouse', team_id: 3 }))
  })
})

describe('GitHub jobs', () => {
  it('shows a workflow job with its repository and links each run to GitHub', async () => {
    renderApp('/jobs/960')
    const panel = await screen.findByRole('region', { name: 'Workflow' })
    expect(within(panel).getByRole('link', { name: 'acme/backups' })).toHaveAttribute('href', '/github')
    const file = within(panel).getByRole('link', { name: /\.github\/workflows\/backup\.yml/ })
    expect(file).toHaveAttribute('href', 'https://github.com/acme/backups/blob/main/.github/workflows/backup.yml')
    expect(file).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getAllByText('GitHub workflow').length).toBeGreaterThan(0)
    expect(screen.queryByRole('region', { name: 'Command' })).not.toBeInTheDocument()

    const link = await screen.findByRole('link', { name: /Open the run on GitHub/ })
    expect(link).toHaveAttribute('href', expect.stringMatching(/^https:\/\/github\.com\/acme\/backups\/actions\/runs\/\d+$/))
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getByText('GitHub keeps the logs of this run: open it on GitHub.')).toBeInTheDocument()
  })

  it('lists GitHub jobs under their type filter', async () => {
    renderApp('/jobs?type=github')
    expect((await screen.findAllByText('acme/backups: Nightly backup')).length).toBeGreaterThan(0)
    expect(screen.getAllByText('acme/backups: Dependency audit').length).toBeGreaterThan(0)
  })
})
