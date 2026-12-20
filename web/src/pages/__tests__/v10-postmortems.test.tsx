import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import type { Incident } from '../../lib/types'

/** A state-changing call of the API, as the interface makes it. */
const send = (method: string, path: string, body?: unknown) =>
  fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

const resolved = (): Incident[] =>
  db
    .incidents()
    .filter((i) => i.status === 'resolved' && i.resolved_at && (i.team_id ?? db.jobs().find((j) => j.id === i.job_id)?.team_id ?? 1) === 1)
    .sort((a, b) => b.resolved_at!.localeCompare(a.resolved_at!))

describe('post-mortems', () => {
  it('lists the demo post-mortem, with its filters', async () => {
    const user = userEvent.setup()
    renderApp('/postmortems')
    const list = await screen.findByRole('list', { name: 'Post-mortems' })
    const latest = resolved()[0]!
    const row = within(list).getByRole('link', { name: latest.title }).closest('li')!
    expect(within(row).getByText('Published')).toBeInTheDocument()
    expect(within(row).getByText('2 open actions')).toBeInTheDocument()

    await user.click(screen.getByRole('radio', { name: 'Drafts' }))
    expect(await screen.findByText('No post-mortem matches these filters.')).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'All' }))
    await user.click(screen.getByRole('checkbox', { name: 'With open actions' }))
    expect(await within(await screen.findByRole('list', { name: 'Post-mortems' })).findByRole('link', { name: latest.title })).toBeInTheDocument()
  })

  it('writes the post-mortem of a resolved incident from its facts, then edits, publishes and exports it', async () => {
    const user = userEvent.setup()
    const incident = resolved()[1]!
    const { router } = renderApp(`/incidents/${incident.id}`)
    await user.click(await screen.findByRole('button', { name: 'Write the post-mortem' }))
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/postmortems\/\d+$/))
    const made = db.state.postmortems!.find((p) => p.incident_id === incident.id)!
    expect(made).toMatchObject({ status: 'draft', actions: [] })
    expect(made.body).toContain('## Timeline')
    expect(made.body).toContain('- **Opened:** ')
    expect(db.state.audit[0]).toMatchObject({ action: 'postmortem.create', target: incident.title })

    // The facts, rendered.
    const text = await screen.findByRole('region', { name: 'Post-mortem' })
    expect(within(text).getByRole('heading', { name: 'Timeline' })).toBeInTheDocument()
    expect(screen.getByText('Draft')).toBeInTheDocument()

    // Editing, with the preview.
    await user.click(within(text).getByRole('button', { name: 'Edit' }))
    const area = within(text).getByLabelText('Post-mortem')
    await user.clear(area)
    await user.type(area, '# Root cause{enter}{enter}A restart during the run.')
    await user.click(within(text).getByRole('radio', { name: 'Preview' }))
    expect(within(text).getByRole('heading', { name: 'Root cause' })).toBeInTheDocument()
    await user.click(within(text).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Post-mortem saved')).toBeInTheDocument()
    expect(made.body).toBe('# Root cause\n\nA restart during the run.')

    // A follow-up action, then checked off.
    const actions = screen.getByRole('region', { name: 'Follow-up actions' })
    await user.type(within(actions).getByLabelText('Action'), 'Retry once')
    await user.type(within(actions).getByLabelText(/Due date/), '2027-01-15')
    await user.click(within(actions).getByRole('button', { name: 'Add the action' }))
    expect(await within(actions).findByText('Retry once')).toBeInTheDocument()
    expect(made.actions[0]).toMatchObject({ text: 'Retry once', due_date: '2027-01-15', done: false })
    await user.click(within(actions).getByRole('checkbox', { name: 'Mark “Retry once” done' }))
    await waitFor(() => expect(made.actions[0]?.done).toBe(true))
    expect(await within(actions).findByText(/^Done by /)).toBeInTheDocument()

    // Publishing, and the download.
    await user.click(screen.getByRole('button', { name: 'Publish' }))
    expect(await screen.findByText('Post-mortem published')).toBeInTheDocument()
    expect(made.status).toBe('published')
    expect(screen.getByRole('link', { name: 'Download (.md)' })).toHaveAttribute('href', `/api/postmortems/${made.id}/export`)
    const exported = await (await fetch(`/api/postmortems/${made.id}/export`)).text()
    expect(exported).toContain('# Root cause\n\nA restart during the run.\n\n## Follow-up actions\n\n- [x] Retry once (due 2027-01-15, done ')
    expect(exported).toContain('Published, last changed ')

    // One per incident: the incident now links to it.
    const again = await send('POST', `/api/incidents/${incident.id}/postmortem`)
    expect(again.status).toBe(409)
  })

  it('refuses an incident that is not resolved, and size and action bounds', async () => {
    const open = db.incidents().find((i) => i.status !== 'resolved')!
    const refused = await send('POST', `/api/incidents/${open.id}/postmortem`)
    expect(refused.status).toBe(409)
    const id = db.state.postmortems?.[0]?.id ?? (await (await fetch('/api/postmortems')).json()).items[0].id
    const patch = (body: unknown, path = '') => send(path ? 'POST' : 'PATCH', `/api/postmortems/${id}${path}`, body)
    expect((await patch({ body: 'x'.repeat(100 * 1024 + 1) })).status).toBe(400)
    expect((await patch({ body: 'é'.repeat(51 * 1024) })).status).toBe(400)
    expect((await patch({ status: 'final' })).status).toBe(400)
    expect((await patch({ text: 'two\nlines' }, '/actions')).status).toBe(400)
    expect((await patch({ text: 'x', due_date: '15/01/2027' }, '/actions')).status).toBe(400)
    expect((await patch({ text: 'x', owner_id: 999 }, '/actions')).status).toBe(400)
  })

  it('shows a viewer the post-mortem without anything to change', async () => {
    db.state.role = 'viewer'
    renderApp('/postmortems')
    const list = await screen.findByRole('list', { name: 'Post-mortems' })
    const link = within(list).getAllByRole('link')[0]!
    await userEvent.setup().click(link)
    const text = await screen.findByRole('region', { name: 'Post-mortem' })
    expect(within(text).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Publish' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Back to draft' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add the action' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Download (.md)' })).toBeInTheDocument()
    const id = db.state.postmortems![0]!.id
    const refused = await send('PATCH', `/api/postmortems/${id}`, { status: 'draft' })
    expect(refused.status).toBe(403)
  })

  it('links the incident to its post-mortem', async () => {
    const latest = resolved()[0]!
    renderApp(`/incidents/${latest.id}`)
    const link = await screen.findByRole('link', { name: 'Post-mortem' })
    expect(link).toHaveAttribute('href', `/postmortems/${db.state.postmortems![0]!.id}`)
  })
})
