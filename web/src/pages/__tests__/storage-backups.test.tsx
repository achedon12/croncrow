import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('backups', () => {
  it('lists backups with download links, makes and deletes one, and saves the schedule', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const panel = await screen.findByRole('region', { name: 'Backups' })
    const list = await within(panel).findByRole('list', { name: 'Backups' })
    const first = db.state.backups[0]!
    const link = within(list).getByRole('link', { name: `Download ${first.name}` })
    expect(link).toHaveAttribute('href', `/api/backups/${first.name}`)
    expect(link).toHaveAttribute('download', first.name)
    expect(within(panel).getByText(/Last backup:/)).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Back Up Now' }))
    await waitFor(() => expect(db.state.backups).toHaveLength(4))
    await waitFor(() => expect(within(list).getAllByRole('listitem')).toHaveLength(4))

    await user.click(within(list).getByRole('button', { name: `Delete ${first.name}` }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete this backup?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.backups.map((b) => b.name)).not.toContain(first.name))

    await user.selectOptions(within(panel).getByLabelText('Schedule'), '12')
    const keep = within(panel).getByLabelText('Backups kept')
    await user.clear(keep)
    await user.type(keep, '0')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    expect(within(panel).getByText('Between 1 and 100.')).toBeInTheDocument()
    await user.clear(keep)
    await user.type(keep, '7')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.settings).toMatchObject({ backup_interval_hours: 12, backup_keep: 7 }))
  })

  it('saves the audit log retention', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const field = await screen.findByLabelText(/Audit log retention/)
    expect(field).toHaveValue(365)
    await user.clear(field)
    await user.type(field, '0')
    const server = screen.getByRole('region', { name: 'Server' })
    await user.click(within(server).getByRole('button', { name: 'Save' }))
    expect(within(server).getByText('Between 1 and 3650.')).toBeInTheDocument()
    await user.clear(field)
    await user.type(field, '90')
    await user.click(within(server).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.settings.audit_retention_days).toBe(90))
  })
})

describe('storage', () => {
  it('shows the usage, adds and deletes a retention rule, and cleans up', async () => {
    const user = userEvent.setup()
    renderApp('/storage')
    expect(await screen.findByText('Database')).toBeInTheDocument()
    expect(screen.getByText('Write-ahead log')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'By host' })).toHaveTextContent('web-1')
    expect(screen.getByRole('region', { name: 'Jobs with the most output' })).toHaveTextContent('artisan schedule:run')
    const rules = screen.getByRole('region', { name: 'Retention rules' })
    expect(within(rules).getByText('backups')).toBeInTheDocument()
    expect(within(rules).getByText('kept 365 days')).toBeInTheDocument()

    await user.type(within(rules).getByLabelText('Tag'), 'web')
    const days = within(rules).getByLabelText('days')
    await user.clear(days)
    await user.type(days, '14')
    await user.click(within(rules).getByRole('button', { name: 'Save Rule' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.tag === 'web')).toMatchObject({ scope: 'tag', days: 14 }))
    expect(await within(rules).findByText('kept 14 days')).toBeInTheDocument()

    await user.click(within(rules).getByRole('radio', { name: 'Job' }))
    await user.selectOptions(within(rules).getByRole('combobox', { name: 'Job' }), '10')
    await user.click(within(rules).getByRole('button', { name: 'Save Rule' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.job_id === 10)).toMatchObject({ scope: 'job', days: 90 }))

    await user.click(within(rules).getByRole('button', { name: 'Delete the rule of web' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete the rule of web?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.tag === 'web')).toBeUndefined())

    await user.click(screen.getByRole('button', { name: 'Clean Now' }))
    const dialog = await screen.findByRole('dialog', { name: 'Clean up now?' })
    await user.click(within(dialog).getByRole('checkbox', { name: /Also rebuild the database file/ }))
    const danger = await screen.findByRole('alertdialog', { name: 'Clean up now?' })
    await user.click(within(danger).getByRole('button', { name: 'Clean Up' }))
    expect(await screen.findByText('Cleanup done: 0 runs deleted, database rebuilt.')).toBeInTheDocument()
    expect(db.state.audit[0]).toMatchObject({ action: 'storage.clean', details: 'vacuum' })
  })

  it('is read-only for viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/storage')
    const rules = await screen.findByRole('region', { name: 'Retention rules' })
    expect(within(rules).queryByRole('button', { name: 'Save Rule' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Clean Now' })).not.toBeInTheDocument()
  })
})
