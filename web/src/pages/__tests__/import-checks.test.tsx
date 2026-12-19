import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import type { SessionTeam } from '../../lib/types'

const EXPORT = JSON.stringify({
  monitors: [
    { key: 'db-backup', name: 'DB backup', type: 'job', schedule: '0 2 * * *', timezone: 'Europe/Paris', tags: ['db'], grace_seconds: 300 },
    { key: 'homepage', name: 'Homepage', type: 'check', schedule: 'every 1 minute' },
  ],
})

/** The session of a member of these teams (a server admin edits every team). */
function withTeams(teams: SessionTeam[]) {
  server.use(
    http.get('/api/session', () =>
      HttpResponse.json({ id: 1, email: db.state.email, role: 'member', csrf_token: db.state.csrf, has_password: true, teams }),
    ),
  )
}

/** Opens the import as a member editing the given teams, or as the demo's server admin (null). */
async function openDialog(teams: SessionTeam[] | null = [{ id: 1, name: 'Default', role: 'editor' }]) {
  if (teams) withTeams(teams)
  const user = userEvent.setup()
  renderApp('/checks')
  await user.click(await screen.findByRole('button', { name: 'Import' }))
  return { user, dialog: await screen.findByRole('dialog', { name: 'Import push checks' }) }
}

describe('importing push checks', () => {
  it('previews a Healthchecks.io project, then imports it', async () => {
    const { user, dialog } = await openDialog()
    expect(within(dialog).getByText(/is used once, to read the project’s checks, and is never stored/)).toBeInTheDocument()
    const key = within(dialog).getByLabelText('API key')
    expect(key).toHaveAttribute('type', 'password')

    // The key is required.
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByText('Required.')).toBeInTheDocument()
    expect(key).toHaveFocus()

    await user.type(key, 'hcro_read_only_key')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByTestId('import-summary')).toHaveTextContent('To create: 3 · Left out: 1 · Already there: 1')
    const list = within(dialog).getByRole('list', { name: 'Checks found' })
    const rows = within(list).getAllByRole('listitem').filter((item) => item.parentElement === list)
    expect(rows).toHaveLength(5)
    expect(rows[0]).toHaveTextContent('New')
    expect(rows[0]).toHaveTextContent('Nightly backup')
    expect(rows[0]).toHaveTextContent('Every day')
    expect(rows[0]).toHaveTextContent('15 min grace')
    expect(rows[0]).toHaveTextContent('db, prod')
    expect(rows[1]).toHaveTextContent('Already there')
    expect(rows[1]).toHaveTextContent('A push check of the team already has this name.')
    expect(rows[2]).toHaveTextContent('Tags left out (Croncrow tags are lowercase letters, digits, - and _, 10 at most): tls/ssl')
    expect(rows[3]).toHaveTextContent('Grace period shortened to 10080 minutes (7 days)')
    expect(rows[3]).toHaveTextContent('Paused at the source')
    expect(rows[4]).toHaveTextContent('Left out')
    expect(rows[4]).toHaveTextContent('The schedule “Mon..Fri 08..18:00” isn’t a cron expression Croncrow can read.')
    // A preview creates nothing.
    expect(db.state.checks.some((check) => check.name === 'Nightly backup')).toBe(false)

    await user.click(within(dialog).getByRole('button', { name: 'Import 3 checks' }))
    expect(await screen.findByText('3 push checks imported')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Import push checks' })).not.toBeInTheDocument())
    expect(await screen.findByRole('link', { name: 'Nightly backup' })).toBeInTheDocument()
    const created = db.state.checks.find((check) => check.name === 'Nightly backup')!
    expect(created.period_seconds).toBe(86400)
    expect(db.state.jobTags[created.id]).toEqual(['db', 'prod'])
  })

  it('shows what the server refuses, and goes back to the form', async () => {
    // Only server admins may point the import at another instance.
    const { user, dialog } = await openDialog(null)
    await user.type(within(dialog).getByLabelText('API key'), 'bad')
    // A server admin edits every team, so chooses one.
    await user.selectOptions(within(dialog).getByLabelText('Team'), 'Default')
    await user.type(within(dialog).getByLabelText(/Instance address/), 'ftp://nope')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByText('Give an address starting with https://')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Instance address/))
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByText(/could not read the checks from Healthchecks.io/)).toBeInTheDocument()
  })

  it('imports a Cronitor export', async () => {
    const { user, dialog } = await openDialog()
    await user.click(within(dialog).getByRole('radio', { name: 'Cronitor' }))
    expect(within(dialog).queryByLabelText('API key')).not.toBeInTheDocument()
    const box = within(dialog).getByLabelText('Cronitor export')
    await user.click(box)
    await user.paste(EXPORT)
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByTestId('import-summary')).toHaveTextContent('To create: 1 · Left out: 1 · Already there: 0')
    expect(within(dialog).getByText('A Cronitor check monitor: only jobs and heartbeats become push checks.')).toBeInTheDocument()
    expect(within(dialog).getByText(/Europe\/Paris/)).toBeInTheDocument()

    // Back to the form, then the import.
    await user.click(within(dialog).getByRole('button', { name: 'Back' }))
    expect(within(dialog).getByLabelText('Cronitor export')).toHaveValue(EXPORT)
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    await user.click(await within(dialog).findByRole('button', { name: 'Import 1 check' }))
    expect(await screen.findByText('1 push check imported')).toBeInTheDocument()
    expect(db.state.checks.find((check) => check.name === 'DB backup')?.schedule).toBe('0 2 * * *')
  })

  it('asks for the team when the user edits several, and hides the import from those who edit none', async () => {
    const { user, dialog } = await openDialog([
      { id: 1, name: 'Ops', role: 'editor' },
      { id: 2, name: 'Data', role: 'admin' },
      { id: 3, name: 'Web', role: 'viewer' },
    ])
    const team = within(dialog).getByLabelText('Team')
    expect(within(team).getAllByRole('option').map((o) => o.textContent)).toEqual(['Choose a team', 'Ops', 'Data'])
    await user.type(within(dialog).getByLabelText('API key'), 'hcro_key')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByText('Choose the team the checks join.')).toBeInTheDocument()
    await user.selectOptions(team, 'Ops')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByTestId('import-summary')).toBeInTheDocument()
  })

  it('is hidden from those who cannot add checks', async () => {
    withTeams([{ id: 1, name: 'Ops', role: 'viewer' }])
    renderApp('/checks')
    expect(await screen.findByRole('heading', { level: 1, name: 'Push checks' })).toBeInTheDocument()
    await screen.findByText('NAS snapshot (Synology)')
    expect(screen.queryByRole('button', { name: 'Import' })).not.toBeInTheDocument()
  })

  it('offers another instance to server administrators only', async () => {
    withTeams([{ id: 1, name: 'Ops', role: 'editor' }])
    server.use(
      http.get('/api/session', () =>
        HttpResponse.json({ id: 2, email: 'ed@example.com', role: 'member', csrf_token: db.state.csrf, teams: [{ id: 1, name: 'Ops', role: 'editor' }] }),
      ),
    )
    const { dialog } = await openDialog()
    expect(within(dialog).getByLabelText('API key')).toBeInTheDocument()
    expect(within(dialog).queryByLabelText(/Instance address/)).not.toBeInTheDocument()
    expect(within(dialog).queryByLabelText('Team')).not.toBeInTheDocument()
  })

  it('is hidden from viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/checks')
    await screen.findByText('NAS snapshot (Synology)')
    expect(screen.queryByRole('button', { name: 'Import' })).not.toBeInTheDocument()
  })
})
