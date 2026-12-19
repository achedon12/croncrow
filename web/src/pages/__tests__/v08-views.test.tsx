import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { parseRunFilters, runFiltersToParams, updateRunFilters } from '../../lib/runFilters'
import { sameFilters, viewFilters, viewHref } from '../../lib/views'

describe('run filters and views helpers', () => {
  it('reads and writes the runs list filters, leaving out defaults and junk', () => {
    const filters = parseRunFilters(new URLSearchParams('status=failed&anomaly=long&range=7d&type=nope&host=x&q=+backup+&page=2'))
    expect(filters).toEqual({ status: 'failed', anomaly: 'long', q: 'backup', page: 2 })
    expect(runFiltersToParams(updateRunFilters(filters, { range: '30d' })).toString()).toBe('status=failed&q=backup&anomaly=long&range=30d')
  })

  it('keeps a list’s filters without its page, and opens a view on its list', () => {
    const filters = viewFilters(new URLSearchParams('status=failing&page=3&q=backup'))
    expect(filters).toEqual({ status: 'failing', q: 'backup' })
    expect(viewHref({ kind: 'jobs', filters })).toBe('/jobs?q=backup&status=failing')
    expect(viewHref({ kind: 'runs', filters: {} })).toBe('/runs')
    expect(sameFilters(filters, { q: 'backup', status: 'failing' })).toBe(true)
    expect(sameFilters(filters, { q: 'backup' })).toBe(false)
  })
})

describe('saved views', () => {
  it('saves the jobs filters as a view, shared with a team, and opens it again', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs?status=failing')
    await screen.findByRole('heading', { level: 1, name: 'Jobs' })
    await user.click(screen.getByRole('button', { name: /Views/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Save current filters as…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Save this view' })
    await user.type(within(dialog).getByLabelText('Name'), 'Failing jobs')
    await user.selectOptions(within(dialog).getByLabelText('Who sees it'), 'Team Default')
    await user.click(within(dialog).getByRole('button', { name: 'Save view' }))
    await waitFor(() => expect(db.state.savedViews).toHaveLength(1))
    expect(db.state.savedViews![0]).toMatchObject({ kind: 'jobs', name: 'Failing jobs', filters: { status: 'failing' }, team_id: 1 })
    // The menu names the view the list shows.
    expect(await screen.findByRole('button', { name: /Failing jobs/ })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /^All statuses/ }))
    await waitFor(() => expect(router.state.location.search).toBe(''))
    await user.click(screen.getByRole('button', { name: /Views/ }))
    await user.click(await screen.findByRole('menuitem', { name: /Failing jobs/ }))
    await waitFor(() => expect(router.state.location.search).toBe('?status=failing'))
  })

  it('lists the runs with their filters and saves them', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/runs')
    await screen.findByRole('heading', { level: 1, name: 'Runs' })
    expect(await screen.findByText(/\d+ runs/)).toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Run status'), 'failed')
    await waitFor(() => expect(router.state.location.search).toBe('?status=failed'))
    await waitFor(() => expect(screen.queryAllByText('Succeeded')).toHaveLength(1)) // the option of the status filter
    expect(screen.getAllByText('Failed').length).toBeGreaterThan(1)
    await user.selectOptions(screen.getByLabelText('Period'), '30d')
    await waitFor(() => expect(router.state.location.search).toBe('?status=failed&range=30d'))

    await user.click(screen.getByRole('button', { name: /Views/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Save current filters as…' }))
    const dialog = await screen.findByRole('dialog', { name: 'Save this view' })
    await user.type(within(dialog).getByLabelText('Name'), 'Failures this month')
    await user.click(within(dialog).getByRole('button', { name: 'Save view' }))
    await waitFor(() => expect(db.state.savedViews?.[0]).toMatchObject({ kind: 'runs', filters: { status: 'failed', range: '30d' }, team_id: null }))

    // Renamed then deleted from the manage dialog.
    await user.click(screen.getByRole('button', { name: /Failures this month/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Manage my views' }))
    const manage = await screen.findByRole('dialog', { name: 'My views' })
    const name = within(manage).getByLabelText('Name')
    await user.clear(name)
    await user.type(name, 'Monthly failures{Enter}')
    await waitFor(() => expect(db.state.savedViews?.[0]?.name).toBe('Monthly failures'))
    await user.click(within(manage).getByRole('button', { name: 'Delete Monthly failures' }))
    await waitFor(() => expect(db.state.savedViews).toEqual([]))
  })

  it('offers the saved views in the command palette', async () => {
    db.state.savedViews = [
      { id: 5000, user_id: 1, team_id: null, kind: 'runs', name: 'Slow backups', filters: { anomaly: 'long', q: 'backup' }, created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z' },
    ]
    const user = userEvent.setup()
    const { router } = renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.click(screen.getByRole('button', { name: 'Search jobs, hosts and pages' }))
    const dialog = await screen.findByRole('dialog', { name: 'Command palette' })
    await user.type(within(dialog).getByRole('combobox'), 'slow')
    await user.click(await within(dialog).findByRole('option', { name: /View: Slow backups/ }))
    await waitFor(() => expect(router.state.location.pathname + router.state.location.search).toBe('/runs?anomaly=long&q=backup'))
  })
})
