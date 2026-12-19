import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { bulkOutcome, toggleAll, toggleSelection } from '../../lib/bulk'

/** The jobs' checkboxes of the table (the phone cards repeat them after). */
async function jobBoxes() {
  const table = await screen.findByRole('table')
  return within(table).getAllByRole('checkbox', { name: /^Select (?!every)/ })
}

describe('bulk actions on the jobs list', () => {
  it('selects a range with shift and adds a tag to every job of it', async () => {
    const user = userEvent.setup()
    renderApp('/jobs')
    await user.click(await screen.findByRole('button', { name: 'Select' }))
    const boxes = await jobBoxes()
    await user.click(boxes[0]!)
    await user.keyboard('{Shift>}')
    await user.click(boxes[2]!)
    await user.keyboard('{/Shift}')
    const bar = screen.getByRole('region', { name: 'Actions on the selected jobs' })
    expect(within(bar).getByText('3 jobs selected')).toBeInTheDocument()

    await user.click(within(bar).getByRole('button', { name: 'Add a tag' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a tag' })
    await user.type(within(dialog).getByLabelText('Tag'), 'Bad tag!')
    await user.click(within(dialog).getByRole('button', { name: 'Apply to 3 jobs' }))
    expect(within(dialog).getByRole('alert')).toHaveTextContent('A tag is 1 to 32')
    await user.clear(within(dialog).getByLabelText('Tag'))
    await user.type(within(dialog).getByLabelText('Tag'), 'nightly')
    await user.click(within(dialog).getByRole('button', { name: 'Apply to 3 jobs' }))
    expect(await screen.findByText('3 jobs updated')).toBeInTheDocument()
    await waitFor(() => expect(Object.values(db.state.jobTags).filter((tags) => tags.includes('nightly'))).toHaveLength(3))
    expect(screen.queryByRole('region', { name: 'Actions on the selected jobs' })).not.toBeInTheDocument()
    expect(db.state.audit.filter((e) => e.action === 'job.update' && e.details.includes('tag added: nightly'))).toHaveLength(3)
  })

  it('says when nothing changed, and silences the whole page', async () => {
    const user = userEvent.setup()
    renderApp('/jobs')
    await user.click(await screen.findByRole('button', { name: 'Select' }))
    await jobBoxes()
    await user.click(within(screen.getByRole('table')).getByRole('checkbox', { name: 'Select every job on this page' }))
    const bar = screen.getByRole('region', { name: 'Actions on the selected jobs' })
    const count = (await jobBoxes()).length
    expect(within(bar).getByText(`${count} jobs selected`)).toBeInTheDocument()

    await user.click(within(bar).getByRole('button', { name: 'Remove a tag' }))
    let dialog = await screen.findByRole('dialog', { name: 'Remove a tag' })
    await user.type(within(dialog).getByLabelText('Tag'), 'not-there')
    await user.click(within(dialog).getByRole('button', { name: `Apply to ${count} jobs` }))
    expect(await screen.findByText('Nothing to change: the selected jobs already were that way.')).toBeInTheDocument()

    await user.click(within(screen.getByRole('table')).getByRole('checkbox', { name: 'Select every job on this page' }))
    const before = db.state.silences.length
    await user.click(within(screen.getByRole('region', { name: 'Actions on the selected jobs' })).getByRole('button', { name: 'Silence' }))
    dialog = await screen.findByRole('dialog', { name: 'Silence' })
    await user.type(within(dialog).getByLabelText(/Reason/), 'migration')
    await user.click(within(dialog).getByRole('button', { name: `Apply to ${count} jobs` }))
    expect(await screen.findByText(`${count} jobs updated`)).toBeInTheDocument()
    expect(db.state.silences.length).toBe(before + count)
  })

  it('is not offered to viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs')
    expect(await screen.findByRole('table')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Select' })).not.toBeInTheDocument()
  })
})

describe('bulk selection', () => {
  const order = [1, 2, 3, 4, 5]
  const all = () => true
  it('toggles one job, or a range with shift', () => {
    let s = toggleSelection(new Set(), order, all, 2, null, false)
    expect([...s]).toEqual([2])
    s = toggleSelection(s, order, (id) => id !== 4, 5, 2, true)
    expect([...s].sort()).toEqual([2, 3, 5])
    s = toggleSelection(s, order, all, 3, 5, true)
    expect([...s]).toEqual([2])
  })
  it('selects the page, then none', () => {
    const s = toggleAll(new Set([1]), order, (id) => id < 4)
    expect([...s]).toEqual([1, 2, 3])
    expect(toggleAll(s, order, (id) => id < 4).size).toBe(0)
  })
  it('sums up the result', () => {
    expect(bulkOutcome({ updated: 2, unchanged: 0, refused: 0, results: [] })).toBe('success')
    expect(bulkOutcome({ updated: 0, unchanged: 2, refused: 0, results: [] })).toBe('nothing')
    expect(bulkOutcome({ updated: 1, unchanged: 0, refused: 1, results: [] })).toBe('partial')
  })
})
