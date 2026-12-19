import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { chainView } from '../../mocks/v07chains'

describe('job chains', () => {
  it('lists the chains, creates, changes and deletes one', async () => {
    const user = userEvent.setup()
    renderApp('/chains')
    const list = await screen.findByRole('region', { name: 'Chains' })
    expect(await within(list).findByRole('listitem', { name: 'pg-backup.sh → restic backup' })).toBeInTheDocument()
    expect(within(list).getAllByRole('listitem')).toHaveLength(3)

    await user.click(screen.getByRole('button', { name: 'New Chain' }))
    const dialog = await screen.findByRole('dialog', { name: 'New chain' })
    await user.click(within(dialog).getByRole('button', { name: 'Create Chain' }))
    expect(within(dialog).getAllByText('Required.')).toHaveLength(2)
    await user.selectOptions(within(dialog).getByLabelText(/First job/), 'vacuumdb · db-1')
    await user.selectOptions(within(dialog).getByLabelText(/^Then/), 'vacuumdb · db-1')
    await user.click(within(dialog).getByRole('button', { name: 'Create Chain' }))
    expect(within(dialog).getByText('Pick another job than the first.')).toBeInTheDocument()
    await user.selectOptions(within(dialog).getByLabelText(/^Then/), 'fstrim.timer · db-1')
    await user.clear(within(dialog).getByLabelText(/Within/))
    await user.type(within(dialog).getByLabelText(/Within/), '45')
    await user.click(within(dialog).getByLabelText('it ran although the first one failed'))
    await user.click(within(dialog).getByRole('button', { name: 'Create Chain' }))
    await waitFor(() => expect(db.state.chains.at(-1)).toMatchObject({ upstream_job_id: 11, downstream_job_id: 14, window_minutes: 45, alert_after_failure: false }))
    const row = await within(list).findByRole('listitem', { name: 'vacuumdb → fstrim.timer' })

    await user.click(within(row).getByRole('button', { name: 'Edit chain' }))
    const edit = await screen.findByRole('dialog', { name: 'Edit chain' })
    expect(within(edit).getByLabelText(/First job/)).toBeDisabled()
    await user.clear(within(edit).getByLabelText(/Within/))
    await user.type(within(edit).getByLabelText(/Within/), '0')
    await user.click(within(edit).getByRole('button', { name: 'Save' }))
    expect(within(edit).getByText('Between 1 and 10080.')).toBeInTheDocument()
    await user.clear(within(edit).getByLabelText(/Within/))
    await user.type(within(edit).getByLabelText(/Within/), '90')
    await user.click(within(edit).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.chains.at(-1)?.window_minutes).toBe(90))

    await user.click(within(row).getByRole('button', { name: 'Delete chain' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete this chain?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete chain' }))
    await waitFor(() => expect(db.state.chains).toHaveLength(3))
  })

  it('refuses a loop, as the server does', async () => {
    const user = userEvent.setup()
    renderApp('/chains')
    await user.click(await screen.findByRole('button', { name: 'New Chain' }))
    const dialog = await screen.findByRole('dialog', { name: 'New chain' })
    await user.selectOptions(within(dialog).getByLabelText(/First job/), 'sync-offsite.sh · backup-1')
    await user.selectOptions(within(dialog).getByLabelText(/^Then/), 'pg-backup.sh · db-1')
    await user.click(within(dialog).getByRole('button', { name: 'Create Chain' }))
    expect(await within(dialog).findByText(/would make a loop/)).toBeInTheDocument()
  })

  it('shows the chain of a job as a graph', async () => {
    renderApp('/jobs/17')
    const panel = await screen.findByRole('region', { name: 'Chain' })
    const before = await within(panel).findByRole('list', { name: 'Runs after' })
    expect(within(before).getByRole('link', { name: /pg-backup\.sh/ })).toHaveAttribute('href', '/jobs/10')
    const after = within(panel).getByRole('list', { name: 'Followed by' })
    expect(within(after).getByRole('link', { name: /sync-offsite\.sh/ })).toHaveAttribute('href', '/jobs/19')
    expect(within(panel).getByRole('button', { name: 'Runs after…' })).toBeInTheDocument()
  })

  it('works out the state from the runs like the server', () => {
    const jobs = db.jobs()
    const now = db.now().getTime()
    const view = chainView(db, db.state.chains[0]!, jobs, now)!
    expect(['idle', 'waiting', 'ok', 'missed', 'upstream_failed', 'after_failure']).toContain(view.state)
    // Without runs of the first job, nothing to wait for.
    const idle = chainView(db, { ...db.state.chains[0]!, upstream_job_id: 15 }, jobs, now)
    expect(idle?.state).toBe('idle')
  })

  it('leaves viewers with a read-only list', async () => {
    db.state.role = 'viewer'
    renderApp('/chains')
    const list = await screen.findByRole('region', { name: 'Chains' })
    await within(list).findAllByRole('listitem')
    expect(screen.queryByRole('button', { name: 'New Chain' })).not.toBeInTheDocument()
    expect(within(list).queryByRole('button', { name: 'Edit chain' })).not.toBeInTheDocument()
  })
})
