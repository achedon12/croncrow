import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('tags', () => {
  it('shows own and inherited tags on a job and edits its own', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Tags' })
    expect(within(panel).getByRole('link', { name: 'backups' })).toHaveAttribute('href', '/jobs?tag=backups')
    // From db-1: shown apart.
    expect(within(panel).getByRole('link', { name: 'db' })).toHaveAttribute('title', 'db, from the host')

    await user.click(within(panel).getByRole('button', { name: 'Edit' }))
    const input = within(panel).getByLabelText('Tags of this job')
    await user.type(input, 'Nightly Dumps{Enter}')
    expect(within(panel).getByText('nightly-dumps')).toBeInTheDocument()
    await user.type(input, '-bad{Enter}')
    expect(within(panel).getByRole('alert')).toHaveTextContent('Up to 32 lowercase letters')
    await user.clear(input)
    await user.click(within(panel).getByRole('button', { name: 'Remove backups' }))
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.jobTags[10]).toEqual(['nightly-dumps']))
    expect(await within(panel).findByRole('link', { name: 'nightly-dumps' })).toBeInTheDocument()
  })

  it('stops at the tag limit', async () => {
    const user = userEvent.setup()
    db.state.jobTags[10] = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j']
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Tags' })
    await user.click(within(panel).getByRole('button', { name: 'Edit' }))
    await user.type(within(panel).getByLabelText('Tags of this job'), 'k{Enter}')
    expect(within(panel).getByRole('alert')).toHaveTextContent('10 tags at most.')
  })

  it('edits a host’s tags, which its jobs inherit', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/4')
    const panel = await screen.findByRole('region', { name: 'Tags' })
    await user.click(within(panel).getByRole('button', { name: 'Edit' }))
    await user.type(within(panel).getByLabelText('Tags of this host'), 'iot,')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.hostTags[4]).toEqual(['home', 'iot']))
    const jobs = screen.getByRole('region', { name: 'Scheduled jobs' })
    await waitFor(() => expect(within(jobs).getAllByTitle('iot, from the host').length).toBeGreaterThan(0))
  })

  it('hides the editor from viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Tags' })
    expect(within(panel).getByRole('link', { name: 'backups' })).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
  })

  it('filters the jobs list by tag through the URL', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs')
    const filter = await screen.findByRole('group', { name: 'Filter by tag' })
    await user.click(await within(filter).findByRole('button', { name: /^backups/ }))
    await waitFor(() => expect(router.state.location.search).toBe('?tag=backups'))
    expect(await screen.findByText('12 jobs')).toBeInTheDocument()
    expect(within(filter).getByRole('button', { name: /^backups/ })).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    await waitFor(() => expect(router.state.location.search).toBe(''))
  })

  it('filters the overview by tag', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/?tag=home')
    expect((await screen.findAllByText(/3 jobs/)).length).toBeGreaterThan(0)
    const filter = screen.getByRole('group', { name: 'Filter by tag' })
    await user.click(within(filter).getByRole('button', { name: 'All tags' }))
    await waitFor(() => expect(router.state.location.search).toBe(''))
  })

  it('silences a tag', async () => {
    const user = userEvent.setup()
    renderApp('/silences')
    await user.click(await screen.findByRole('button', { name: /New silence/i }))
    const dialog = await screen.findByRole('dialog')
    await user.selectOptions(within(dialog).getByLabelText('Applies to'), 'tag')
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    expect(within(dialog).getByText('Required.')).toBeInTheDocument()
    await user.selectOptions(await within(dialog).findByLabelText('Tag'), 'backups')
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    await waitFor(() => expect(db.state.silences.at(-1)).toMatchObject({ scope: 'tag', tag: 'backups', host_id: null, job_id: null }))
    const list = screen.getByRole('region', { name: 'Silences' })
    expect(await within(list).findByRole('link', { name: 'backups' })).toHaveAttribute('href', '/jobs?tag=backups')
  })
})

describe('channel routing', () => {
  it('limits a channel to tags and excludes others', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit Phone' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    await user.type(within(dialog).getByLabelText('Only tagged'), 'home{Enter}')
    await user.type(within(dialog).getByLabelText('Except tagged'), 'home{Enter}')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText('A tag cannot be in both lists.')).toBeInTheDocument()
    await user.click(within(dialog).getAllByRole('button', { name: 'Remove home' })[1]!)
    await user.type(within(dialog).getByLabelText('Except tagged'), 'sensors{Enter}')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.name === 'Phone')).toMatchObject({ tags: ['home'], exclude_tags: ['sensors'] })
  })

  it('shows the routing of a channel', async () => {
    renderApp('/notifications')
    expect(await screen.findAllByText('Only tagged')).not.toHaveLength(0)
    expect(screen.getAllByText('Except tagged')).not.toHaveLength(0)
  })
})
