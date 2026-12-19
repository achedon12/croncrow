import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

/** A run of the job with id 2 (sitemap-generate.sh on web-1). */
const runOf = (job: number) => db.runsOf(job)[0]!

describe('notes', () => {
  it('writes, previews, edits and deletes a note on a run', async () => {
    const user = userEvent.setup()
    const run = runOf(2)
    renderApp(`/jobs/2?run=${run.id}`)
    const notes = await screen.findByRole('region', { name: /^Notes/ })
    expect(await within(notes).findByText(/No notes yet/)).toBeInTheDocument()

    await user.click(within(notes).getByLabelText('Add a note'))
    await user.paste('Rotated the **API key**, see [the ticket](https://example.com/T-12).')
    await user.click(within(notes).getByRole('radio', { name: 'Preview' }))
    expect(within(notes).getByText('API key').tagName).toBe('STRONG')
    await user.click(within(notes).getByRole('radio', { name: 'Write' }))
    await user.click(within(notes).getByRole('button', { name: 'Add note' }))
    await waitFor(() => expect(db.state.notes?.filter((n) => n.run_id === run.id)).toHaveLength(1))
    const link = await within(notes).findByRole('link', { name: 'the ticket' })
    expect(link).toHaveAttribute('href', 'https://example.com/T-12')
    expect(within(notes).getByText(db.state.email)).toBeInTheDocument()

    await user.click(within(notes).getByRole('button', { name: 'Edit' }))
    const field = within(notes).getByLabelText('Note')
    await user.clear(field)
    await user.type(field, 'Key rotated.')
    await user.click(within(notes).getByRole('button', { name: 'Save' }))
    expect(await within(notes).findByText('Key rotated.')).toBeInTheDocument()
    expect(within(notes).getByText('edited')).toBeInTheDocument()

    await user.click(within(notes).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete this note?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.notes?.filter((n) => n.run_id === run.id)).toHaveLength(0))
    expect(db.state.audit.map((e) => e.action)).toEqual(expect.arrayContaining(['note.create', 'note.update', 'note.delete']))
  })

  it('never renders raw HTML or unsafe links', async () => {
    const run = runOf(2)
    db.state.notes = [
      {
        id: 1,
        run_id: run.id,
        incident_id: null,
        author: { kind: 'user', name: 'someone@example.com' },
        body: '<img src=x onerror="alert(1)"> <b>bold</b> [click](javascript:alert(1))',
        created_at: db.now().toISOString(),
        updated_at: null,
      },
    ]
    const { container } = renderApp(`/jobs/2?run=${run.id}`)
    const notes = await screen.findByRole('region', { name: /^Notes/ })
    expect(await within(notes).findByText(/<img src=x/)).toBeInTheDocument()
    expect(container.querySelector('img[src="x"]')).toBeNull()
    expect(container.querySelector('b')).toBeNull()
    expect(container.querySelector('a[href^="javascript"]')).toBeNull()
  })

  it('lets viewers read the notes of an incident, without writing', async () => {
    db.state.role = 'viewer'
    const incident = db.incidents().find((i) => i.job_id === 2)!
    db.state.notes = [
      {
        id: 1,
        run_id: null,
        incident_id: incident.id,
        author: { kind: 'user', name: 'ops@example.com' },
        body: 'Looking at the upstream API.',
        created_at: db.now().toISOString(),
        updated_at: null,
      },
    ]
    renderApp(`/incidents/${incident.id}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'sitemap-generate.sh on web-1' })).toBeInTheDocument()
    const notes = await screen.findByRole('region', { name: /^Notes/ })
    expect(await within(notes).findByText('Looking at the upstream API.')).toBeInTheDocument()
    expect(within(notes).queryByLabelText('Add a note')).not.toBeInTheDocument()
    expect(within(notes).queryByRole('button', { name: 'Edit' })).not.toBeInTheDocument()
    expect(within(notes).queryByRole('button', { name: 'Delete' })).not.toBeInTheDocument()
  })
})
