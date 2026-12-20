import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { sortAnnouncements } from '../../lib/announcements'
import type { StatusAnnouncement } from '../../lib/types'

/** A state-changing call of the API, as the interface makes it. */
const send = (method: string, path: string, body?: unknown) =>
  fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

const PAGE = '/status-pages/1/announcements'

describe('status page announcements', () => {
  it('opens from the status pages and shows the demo ones, current first, with the feeds', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/status-pages')
    await user.click(await screen.findByRole('link', { name: 'Announcements of Acme shop' }))
    await waitFor(() => expect(router.state.location.pathname).toBe(PAGE))

    const current = await screen.findByRole('region', { name: 'Current' })
    expect(within(current).getByRole('heading', { name: 'Payment provider update' })).toBeInTheDocument()
    expect(within(current).getByText('Scheduled')).toBeInTheDocument()
    const past = screen.getByRole('region', { name: 'Past' })
    const titles = within(past).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)
    expect(titles).toEqual(['Nightly backups delayed', 'Database upgrade'])
    expect(within(past).getByText('Completed')).toBeInTheDocument()
    const timeline = within(past).getByRole('list', { name: 'Updates of Nightly backups delayed' })
    const steps = within(timeline).getAllByRole('listitem')
    expect(steps).toHaveLength(3)
    expect(within(steps[0]!).getByText('Resolved')).toBeInTheDocument()
    expect(within(steps[2]!).getByText('Investigating')).toBeInTheDocument()

    const feeds = screen.getByRole('region', { name: 'Feeds and history' })
    expect(within(feeds).getByText('https://croncrow.example.com/status/k3V9tqXo2LbR8wNc5yZf1A/feed.atom')).toBeInTheDocument()
    expect(within(feeds).getByText('https://croncrow.example.com/status/k3V9tqXo2LbR8wNc5yZf1A/feed.rss')).toBeInTheDocument()
    expect(within(feeds).getByRole('link', { name: 'Public history' })).toHaveAttribute('href', 'https://croncrow.example.com/status/k3V9tqXo2LbR8wNc5yZf1A/history')
  })

  it('posts an incident, updates and resolves it, then deletes it', async () => {
    const user = userEvent.setup()
    renderApp(PAGE)
    await user.click(await screen.findByRole('button', { name: 'Post an Incident' }))
    const dialog = await screen.findByRole('dialog', { name: 'New incident' })
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getAllByText('Required.')).toHaveLength(2)
    await user.type(within(dialog).getByLabelText('Title'), 'Checkout is slow')
    await user.type(within(dialog).getByLabelText('Message'), 'We are looking into it.{enter}More soon.')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Announcement posted.')).toBeInTheDocument()
    const made = db.state.announcements!.find((a) => a.title === 'Checkout is slow')!
    expect(made).toMatchObject({ kind: 'incident', incident_state: 'investigating', page_id: 1 })
    expect(made.updates[0]).toMatchObject({ state: 'investigating', body: 'We are looking into it.\nMore soon.' })
    expect(db.state.audit[0]).toMatchObject({ action: 'status_announcement.create', target: 'Acme shop' })

    const current = screen.getByRole('region', { name: 'Current' })
    expect(await within(current).findByRole('heading', { name: 'Checkout is slow' })).toBeInTheDocument()
    await user.click(within(current).getByRole('button', { name: 'Post an update to Checkout is slow' }))
    const update = await screen.findByRole('dialog', { name: 'Update Checkout is slow' })
    // The next state is proposed.
    expect(within(update).getByLabelText('State')).toHaveValue('identified')
    await user.selectOptions(within(update).getByLabelText('State'), 'resolved')
    await user.type(within(update).getByLabelText('Message'), 'Back to normal.')
    await user.click(within(update).getByRole('button', { name: 'Post an Update' }))
    expect(await screen.findByText('Update posted.')).toBeInTheDocument()
    expect(made).toMatchObject({ incident_state: 'resolved' })
    expect(made.resolved_at).not.toBeNull()
    const past = await screen.findByRole('region', { name: 'Past' })
    expect(await within(past).findByRole('heading', { name: 'Checkout is slow' })).toBeInTheDocument()

    await user.click(within(past).getByRole('button', { name: 'Delete Checkout is slow' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete Checkout is slow?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.announcements!.some((a) => a.title === 'Checkout is slow')).toBe(false))
    expect(db.state.audit[0]).toMatchObject({ action: 'status_announcement.delete' })
  })

  it('plans a maintenance, checks its window and moves it', async () => {
    const user = userEvent.setup()
    renderApp(PAGE)
    await user.click(await screen.findByRole('button', { name: 'Plan a Maintenance' }))
    const dialog = await screen.findByRole('dialog', { name: 'New maintenance' })
    await user.type(within(dialog).getByLabelText('Title'), 'Search reindex')
    const start = within(dialog).getByLabelText('Starts')
    const end = within(dialog).getByLabelText('Ends')
    await user.clear(end)
    await user.type(end, '2020-01-01T10:00')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText('The end must come after the start, at most 31 days later.')).toBeInTheDocument()
    await user.clear(start)
    await user.type(start, '2099-03-01T10:00')
    await user.clear(end)
    await user.type(end, '2099-03-01T11:30')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    // Within a year of now only, as the server says.
    expect(await within(dialog).findByText(/starts_at must be within a year of now/)).toBeInTheDocument()

    const soon = new Date(db.now().getTime() + 2 * 86_400_000)
    const pad = (n: number) => String(n).padStart(2, '0')
    const local = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
    await user.clear(start)
    await user.type(start, local(soon))
    await user.clear(end)
    await user.type(end, local(new Date(soon.getTime() + 90 * 60_000)))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Announcement posted.')).toBeInTheDocument()
    const made = db.state.announcements!.find((a) => a.title === 'Search reindex')!
    expect(new Date(made.ends_at!).getTime() - new Date(made.starts_at!).getTime()).toBe(90 * 60_000)

    const current = screen.getByRole('region', { name: 'Current' })
    await user.click(await within(current).findByRole('button', { name: 'Edit Search reindex' }))
    const edit = await screen.findByRole('dialog', { name: 'Edit the announcement' })
    expect(within(edit).queryByLabelText('State')).not.toBeInTheDocument()
    await user.type(within(edit).getByLabelText(/Description/), 'Search may miss new products.')
    await user.click(within(edit).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Announcement saved.')).toBeInTheDocument()
    expect(made.body).toBe('Search may miss new products.')
    expect(db.state.audit[0]).toMatchObject({ action: 'status_announcement.edit' })
  })

  it('refuses what the server refuses', async () => {
    const base = '/api/status-pages/1/announcements'
    expect((await send('POST', base, { kind: 'outage', title: 'x', body: 'y' })).status).toBe(400)
    expect((await send('POST', base, { kind: 'incident', title: 'two\nlines', body: 'y' })).status).toBe(400)
    expect((await send('POST', base, { kind: 'incident', title: 'x', body: 'y'.repeat(5001) })).status).toBe(400)
    expect((await send('POST', base, { kind: 'incident', title: 'x' })).status).toBe(400)
    expect((await send('POST', '/api/status-pages/99/announcements', { kind: 'incident', title: 'x', body: 'y' })).status).toBe(404)
    expect((await send('PATCH', `${base}/2`, { body: 'x' })).status).toBe(400)
    expect((await send('POST', `${base}/1/updates`, { state: 'resolved', body: 'x' })).status).toBe(409)
    expect((await send('POST', `${base}/2/updates`, { state: 'fixed', body: 'x' })).status).toBe(400)
    expect((await send('DELETE', `${base}/999`)).status).toBe(404)
  })

  it('is read-only for viewers', async () => {
    db.state.role = 'viewer'
    renderApp(PAGE)
    expect(await screen.findByRole('region', { name: 'Current' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Post an Incident' })).not.toBeInTheDocument()
    expect(screen.queryByRole('group', { name: /^Actions for/ })).not.toBeInTheDocument()
    expect((await send('POST', '/api/status-pages/1/announcements', { kind: 'incident', title: 'x', body: 'y' })).status).toBe(403)
    expect((await send('DELETE', '/api/status-pages/1/announcements/2')).status).toBe(403)
  })
})

describe('sortAnnouncements', () => {
  const at = (h: number) => new Date(Date.UTC(2026, 0, 1, h)).toISOString()
  const a = (id: number, kind: StatusAnnouncement['kind'], active: boolean, extra: Partial<StatusAnnouncement> = {}): StatusAnnouncement => ({
    id,
    page_id: 1,
    kind,
    title: `#${id}`,
    body: '',
    state: kind === 'incident' ? (active ? 'investigating' : 'resolved') : active ? 'upcoming' : 'completed',
    active,
    starts_at: null,
    ends_at: null,
    resolved_at: null,
    author: null,
    created_at: at(0),
    updated_at: at(id),
    updates: [],
    ...extra,
  })
  it('puts current incidents first, then maintenance by start, then the rest newest first', () => {
    const list = [
      a(1, 'incident', false),
      a(2, 'maintenance', true, { starts_at: at(9) }),
      a(3, 'maintenance', true, { starts_at: at(5) }),
      a(4, 'incident', true),
      a(5, 'maintenance', false),
      a(6, 'incident', true),
    ]
    expect(sortAnnouncements(list).map((x) => x.id)).toEqual([6, 4, 3, 2, 5, 1])
  })
})
