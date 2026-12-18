import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('escalation rules', () => {
  it('lists, creates, disables and deletes rules', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    const section = await screen.findByRole('region', { name: 'Escalation' })
    expect(await within(section).findByText('Every incident still open after 30 min also goes to Ops team.')).toBeInTheDocument()
    expect(within(section).getByText('Incidents of jobs tagged backups still open after 60 min also go to Phone.')).toBeInTheDocument()

    await user.click(within(section).getByRole('button', { name: 'Add Rule' }))
    const dialog = await screen.findByRole('dialog', { name: 'New escalation rule' })
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getAllByText('Required.').length).toBeGreaterThan(0)
    await user.type(within(dialog).getByLabelText('Name'), 'Database on-call')
    await user.click(within(dialog).getByRole('radio', { name: 'Of a tag' }))
    await user.type(within(dialog).getByLabelText('Tag'), 'db')
    const after = within(dialog).getByLabelText(/Escalate after/)
    await user.clear(after)
    await user.type(after, '15')
    await user.selectOptions(within(dialog).getByLabelText('Send to'), '#infra-alerts')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.escalations).toHaveLength(3))
    expect(db.state.escalations[2]).toMatchObject({ name: 'Database on-call', match: 'tag', tag: 'db', after_minutes: 15, target_channel_id: 2, enabled: true })
    expect(await within(section).findByText('Incidents of jobs tagged db still open after 15 min also go to #infra-alerts.')).toBeInTheDocument()

    await user.click(within(section).getByRole('switch', { name: 'Enable Database on-call' }))
    await waitFor(() => expect(db.state.escalations[2]?.enabled).toBe(false))

    await user.click(within(section).getByRole('button', { name: 'Delete Database on-call' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete Database on-call?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.escalations).toHaveLength(2))
  })

  it('is read-only for viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/notifications')
    const section = await screen.findByRole('region', { name: 'Escalation' })
    expect(await within(section).findByText('Page on-call after 30 min')).toBeInTheDocument()
    expect(within(section).queryByRole('button', { name: 'Add Rule' })).not.toBeInTheDocument()
    expect(within(section).queryByRole('switch')).not.toBeInTheDocument()
  })
})
