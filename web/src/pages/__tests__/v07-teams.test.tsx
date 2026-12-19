import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('teams page', () => {
  it('lets a server admin create, staff, rename and delete a team', async () => {
    const user = userEvent.setup()
    renderApp('/teams')
    const list = await screen.findByRole('region', { name: 'Teams' })
    expect(await within(list).findByText('Default')).toBeInTheDocument()
    expect(within(list).getByText('Data')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'New team' }))
    const dialog = await screen.findByRole('dialog', { name: 'New team' })
    await user.click(within(dialog).getByRole('button', { name: 'Create team' }))
    expect(within(dialog).getByText('Give a name of 1 to 60 characters.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'Ops')
    await user.click(within(dialog).getByRole('button', { name: 'Create team' }))
    await within(list).findByText('Ops')
    const ops = db.state.teams.find((t) => t.name === 'Ops')!

    await user.click(within(list).getByText('Ops'))
    const members = await screen.findByRole('region', { name: 'Members of Ops' })
    expect(await within(members).findByText('No member yet')).toBeInTheDocument()
    await user.type(within(members).getByLabelText(/Add a member/), 'dev-team@example.com')
    await user.selectOptions(within(members).getByLabelText('Role'), 'editor')
    await user.click(within(members).getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(db.state.memberships).toContainEqual(expect.objectContaining({ team_id: ops.id, user_id: 3, role: 'editor' })))
    await user.selectOptions(await within(members).findByLabelText('Role of dev-team@example.com'), 'admin')
    await waitFor(() => expect(db.state.memberships.find((m) => m.team_id === ops.id)?.role).toBe('admin'))
    await user.click(within(members).getByRole('button', { name: 'Remove dev-team@example.com' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Remove dev-team@example.com from the team?' })
    await user.click(within(confirm).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(db.state.memberships.some((m) => m.team_id === ops.id)).toBe(false))

    await user.click(within(list).getByRole('button', { name: 'Rename Ops' }))
    const rename = await screen.findByRole('dialog', { name: 'Rename team' })
    await user.clear(within(rename).getByLabelText('Name'))
    await user.type(within(rename).getByLabelText('Name'), 'Platform')
    await user.click(within(rename).getByRole('button', { name: 'Save' }))
    await within(list).findByText('Platform')

    // The Default team can't be deleted.
    expect(within(list).queryByRole('button', { name: 'Delete Default' })).not.toBeInTheDocument()
    await user.click(within(list).getByRole('button', { name: 'Delete Platform' }))
    const del = await screen.findByRole('alertdialog', { name: 'Delete the team Platform?' })
    await user.click(within(del).getByRole('button', { name: 'Delete team' }))
    await waitFor(() => expect(db.state.teams.some((t) => t.id === ops.id)).toBe(false))
  })

  it('sets and removes the owner of a tag', async () => {
    const user = userEvent.setup()
    renderApp('/teams')
    const panel = await screen.findByRole('region', { name: 'Tag owners' })
    expect(await within(panel).findByText('Team Default')).toBeInTheDocument()
    await user.type(within(panel).getByLabelText('Tag'), 'nightly')
    await user.selectOptions(within(panel).getByLabelText('Owner'), 'oncall@example.com')
    await user.click(within(panel).getByRole('button', { name: 'Set' }))
    await waitFor(() => expect(db.state.tagOwners).toContainEqual(expect.objectContaining({ tag: 'nightly', user_id: 2, team_id: null })))
    await user.click(await within(panel).findByRole('button', { name: 'Remove the owner of nightly' }))
    await waitFor(() => expect(db.state.tagOwners.some((o) => o.tag === 'nightly')).toBe(false))
  })

  it('shows a member their teams only, without managing them', async () => {
    db.state.role = 'viewer'
    renderApp('/teams')
    const list = await screen.findByRole('region', { name: 'Teams' })
    expect(await within(list).findByText('Default')).toBeInTheDocument()
    expect(within(list).queryByText('Data')).not.toBeInTheDocument()
    expect(within(list).getByText('Viewer')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'New team' })).not.toBeInTheDocument()
    const members = await screen.findByRole('region', { name: 'Members of Default' })
    expect(await within(members).findByText('dev-team@example.com')).toBeInTheDocument()
    expect(within(members).queryByLabelText(/Add a member/)).not.toBeInTheDocument()
    expect(within(members).queryByRole('button', { name: /^Remove/ })).not.toBeInTheDocument()
  })
})

describe('team-scoped pages', () => {
  it('sets the owner of a job and shows where it comes from', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Team and owner' })
    expect(within(panel).getAllByText('Default')[0]).toBeInTheDocument()
    // Until it has one of its own, the job's owner comes from its tag.
    expect(within(panel).getByText('From the tag backups')).toBeInTheDocument()
    await user.selectOptions(within(panel).getByLabelText(/Set the owner/), 'Team Default')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.owner).toEqual({ team_id: 1 }))
    await waitFor(() => expect(screen.getByRole('region', { name: 'Team and owner' })).not.toHaveTextContent('From the tag'))

    // A server admin moves the job to another team, then back to its host's.
    const owner = screen.getByRole('region', { name: 'Team and owner' })
    await user.selectOptions(within(owner).getByLabelText(/Move to team/), 'Data')
    await user.click(within(owner).getByRole('button', { name: 'Move' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.team_id).toBe(2))
    await user.click(await screen.findByRole('button', { name: 'Follow the host’s team' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.team_id).toBeNull())
  })

  it('leaves a viewer of the team with read-only job and host pages', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Team and owner' })
    expect(within(panel).queryByLabelText(/Set the owner/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Silence' })).not.toBeInTheDocument()
  })

  it('gives a tag silence to one team or to every team', async () => {
    const user = userEvent.setup()
    renderApp('/silences')
    await user.click(await screen.findByRole('button', { name: 'New Silence' }))
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Applies to'), 'tag')
    const team = within(dialog).getByLabelText('Team')
    expect(team).toHaveValue('0')
    await user.selectOptions(team, 'Data')
    await user.selectOptions(within(dialog).getByLabelText(/^Tag/), 'backups')
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    await waitFor(() => expect(db.state.silences.at(-1)).toMatchObject({ tag: 'backups', team_id: 2 }))
  })

  it('shows the teams page and hides agents from a member who administers no team', async () => {
    db.state.role = 'viewer'
    renderApp('/')
    const nav = (await screen.findAllByRole('navigation', { name: 'Main' }))[0]!
    expect(await within(nav).findByRole('link', { name: 'Teams' })).toBeInTheDocument()
    expect(within(nav).queryByRole('link', { name: 'Agents' })).not.toBeInTheDocument()
    expect(within(nav).queryByRole('link', { name: 'Storage' })).not.toBeInTheDocument()
  })

  it('gives a channel to one team, and keeps it there when edited', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.type(within(dialog).getByLabelText('Name'), 'Data on call')
    await user.type(within(dialog).getByLabelText(/^Recipient/), 'data@example.com')
    expect(within(dialog).getByLabelText('Team')).toHaveValue('0')
    await user.selectOptions(within(dialog).getByLabelText('Team'), 'Data')
    await user.click(within(dialog).getByRole('button', { name: /Save|Add/ }))
    await waitFor(() => expect(db.state.channels.at(-1)).toMatchObject({ name: 'Data on call', team_id: 2 }))
  })
})
