import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { parseBaseURL, parseProject } from '../../lib/gitlab'

const TOKEN = 'glpat-AbCdEfGhIjKlMnOpQrSt'

describe('parseBaseURL', () => {
  it('accepts an https GitLab and refuses the rest', () => {
    expect(parseBaseURL('https://gitlab.com/')).toBe('https://gitlab.com')
    expect(parseBaseURL(' https://GitLab.Example.com/gitlab ')).toBe('https://gitlab.example.com/gitlab')
    expect(parseBaseURL('http://gitlab.example.com')).toBeNull()
    expect(parseBaseURL('https://user:pw@gitlab.example.com')).toBeNull()
    expect(parseBaseURL('https://gitlab.example.com/api/v4')).toBeNull()
    expect(parseBaseURL('https://gitlab.example.com/?a=1')).toBeNull()
    expect(parseBaseURL('gitlab.example.com')).toBeNull()
  })
})

describe('parseProject', () => {
  it('reads a path or an address, and the GitLab of another address', () => {
    expect(parseProject('acme/backups', 'https://gitlab.com')).toEqual({ path: 'acme/backups' })
    expect(parseProject('https://gitlab.com/acme/infra/backups.git', 'https://gitlab.com')).toEqual({ path: 'acme/infra/backups' })
    expect(parseProject('https://gitlab.com/acme/backups/-/pipeline_schedules', 'https://gitlab.com')).toEqual({ path: 'acme/backups' })
    expect(parseProject('https://git.acme.dev/ops/cron', 'https://gitlab.com')).toEqual({ path: 'ops/cron', base: 'https://git.acme.dev' })
    expect(parseProject('acme', 'https://gitlab.com')).toBeNull()
    expect(parseProject('acme/../x', 'https://gitlab.com')).toBeNull()
    expect(parseProject('http://git.acme.dev/ops/cron', 'https://gitlab.com')).toBeNull()
  })
})

describe('GitLab projects', () => {
  it('lists the seeded project with its status', async () => {
    renderApp('/gitlab')
    const row = await screen.findByTestId('gitlab-project-971')
    expect(within(row).getByRole('link', { name: /acme\/platform/ })).toHaveAttribute('rel', 'noopener noreferrer')
    expect(within(row).getByText('Polling')).toBeInTheDocument()
    expect(within(row).getByText('2 pipeline schedules')).toBeInTheDocument()
    expect(within(row).getByText('glpat-…r2Kd')).toBeInTheDocument()
    expect(within(row).getByText('1,994 left')).toBeInTheDocument()
  })

  it('adds a self-hosted project, the token kept out of the page', async () => {
    const user = userEvent.setup()
    renderApp('/gitlab')
    await user.click(await screen.findByRole('button', { name: 'Add a Project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Project' })
    const base = within(dialog).getByLabelText('GitLab address')
    await user.clear(base)
    await user.type(base, 'https://git.acme.dev')
    await user.type(within(dialog).getByLabelText('Project'), 'ops/cron')
    const token = within(dialog).getByLabelText('Access token')
    expect(token).toHaveAttribute('type', 'password')
    await user.type(token, TOKEN)
    await user.click(within(dialog).getByRole('button', { name: 'Add Project' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    const added = db.state.gitlabProjects!.at(-1)!
    expect(added).toMatchObject({ base_url: 'https://git.acme.dev', path: 'ops/cron', name: 'git.acme.dev/ops/cron', token_hint: 'glpat-…QrSt' })
    expect(JSON.stringify(db.state)).not.toContain(TOKEN)
    const row = await screen.findByTestId(`gitlab-project-${added.id}`)
    expect(within(row).getByText('Waiting')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Test Access' }))
    expect(await within(row).findByText(/The test failed: 404 Not Found/)).toBeInTheDocument()
  })

  it('checks the form before sending it', async () => {
    const user = userEvent.setup()
    renderApp('/gitlab')
    await user.click(await screen.findByRole('button', { name: 'Add a Project' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a Project' })
    const base = within(dialog).getByLabelText('GitLab address')
    await user.clear(base)
    await user.type(base, 'http://10.0.0.5')
    await user.type(within(dialog).getByLabelText('Project'), 'acme')
    await user.type(within(dialog).getByLabelText('Access token'), 'not a token')
    await user.click(within(dialog).getByRole('button', { name: 'Add Project' }))
    expect(within(dialog).getByText(/An https address such as/)).toBeInTheDocument()
    expect(within(dialog).getByText(/Write its full path/)).toBeInTheDocument()
    expect(within(dialog).getByText(/does not look like a GitLab token/)).toBeInTheDocument()
    expect(db.state.gitlabProjects).toHaveLength(1)
  })

  it('keeps the token on edit, and asks for a new one for another GitLab', async () => {
    const user = userEvent.setup()
    renderApp('/gitlab')
    const row = await screen.findByTestId('gitlab-project-971')
    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    let dialog = await screen.findByRole('dialog', { name: 'Edit Project' })
    expect(within(dialog).getByText('Leave empty to keep the current token (glpat-…r2Kd).')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Poll every/))
    await user.type(within(dialog).getByLabelText(/Poll every/), '15')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.gitlabProjects![0]).toMatchObject({ interval_seconds: 900, token_hint: 'glpat-…r2Kd' }))

    await user.click(within(row).getByRole('button', { name: 'Edit' }))
    dialog = await screen.findByRole('dialog', { name: 'Edit Project' })
    const base = within(dialog).getByLabelText('GitLab address')
    await user.clear(base)
    await user.type(base, 'https://evil.example')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText(/Another GitLab or project needs a new token/)).toBeInTheDocument()
    expect(db.state.gitlabProjects![0]!.base_url).toBe('https://gitlab.com')
  })

  it('removes a project and its jobs', async () => {
    const user = userEvent.setup()
    renderApp('/gitlab')
    const row = await screen.findByTestId('gitlab-project-971')
    await user.click(within(row).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove acme/platform?' })
    expect(within(dialog).getByText(/Its 2 jobs, with their runs and alerts, are deleted/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('No project yet')).toBeInTheDocument()
    expect(db.jobs().some((j) => j.type === 'gitlab')).toBe(false)
  })

  it('explains how to turn GitLab projects on without CRONCROW_SECRET_KEY', async () => {
    server.use(http.get('/api/gitlab/projects', () => HttpResponse.json({ error: 'GitLab projects need CRONCROW_SECRET_KEY' }, { status: 409 })))
    renderApp('/gitlab')
    expect(await screen.findByText('GitLab projects are turned off')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a Project' })).not.toBeInTheDocument()
  })

  it('shows no management buttons to a viewer of the project’s team', async () => {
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
    renderApp('/gitlab')
    const row = await screen.findByTestId('gitlab-project-971')
    expect(within(row).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: 'Test Access' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add a Project' })).not.toBeInTheDocument()
  })
})

describe('GitLab jobs', () => {
  it('shows a schedule job with its project and links each pipeline to GitLab', async () => {
    renderApp('/jobs/975')
    const panel = await screen.findByRole('region', { name: 'Pipeline schedule' })
    expect(within(panel).getByRole('link', { name: 'acme/platform' })).toHaveAttribute('href', '/gitlab')
    const schedule = within(panel).getByRole('link', { name: /#118/ })
    expect(schedule).toHaveAttribute('href', 'https://gitlab.com/acme/platform/-/pipeline_schedules')
    expect(schedule).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getAllByText('GitLab schedule').length).toBeGreaterThan(0)
    expect(screen.queryByRole('region', { name: 'Command' })).not.toBeInTheDocument()

    const link = await screen.findByRole('link', { name: /Open the pipeline on GitLab/ })
    expect(link).toHaveAttribute('href', expect.stringMatching(/^https:\/\/gitlab\.com\/acme\/platform\/-\/pipelines\/\d+$/))
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(screen.getByText('GitLab keeps the logs of this pipeline: open it on GitLab.')).toBeInTheDocument()
  })

  it('lists GitLab jobs under their type filter', async () => {
    renderApp('/jobs?type=gitlab')
    expect((await screen.findAllByText('acme/platform: Nightly database dump')).length).toBeGreaterThan(0)
    expect(screen.queryByText('acme/backups: Nightly backup')).not.toBeInTheDocument()
  })
})
