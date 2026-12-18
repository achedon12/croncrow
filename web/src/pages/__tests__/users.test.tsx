import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('users', () => {
  it('lists accounts, adds a viewer, promotes and removes one', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=users')
    expect(await screen.findByText('oncall@example.com')).toBeInTheDocument()
    expect(screen.getByText('(you)')).toBeInTheDocument()
    expect(screen.getByText('Owner')).toBeInTheDocument()
    // The owner and the caller have no actions.
    expect(screen.queryByRole('button', { name: `Actions for ${db.state.users[0]!.email}` })).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Add a user' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a user' })
    await user.type(within(dialog).getByLabelText('Email'), 'nope')
    await user.type(within(dialog).getByLabelText('Password'), 'short')
    await user.click(within(dialog).getByRole('button', { name: 'Add a user' }))
    expect(within(dialog).getByText('Enter a valid email address.')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText('Email'))
    await user.type(within(dialog).getByLabelText('Email'), 'new@example.com')
    await user.clear(within(dialog).getByLabelText('Password'))
    await user.type(within(dialog).getByLabelText('Password'), 'a long password')
    await user.type(within(dialog).getByLabelText('Confirm new password'), 'a long password')
    await user.click(within(dialog).getByRole('button', { name: 'Add a user' }))
    expect(await screen.findByText('new@example.com')).toBeInTheDocument()
    expect(db.state.users.at(-1)).toMatchObject({ email: 'new@example.com', role: 'viewer' })

    await user.click(screen.getByRole('button', { name: 'Actions for new@example.com' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Make admin' }))
    await waitFor(() => expect(db.state.users.at(-1)?.role).toBe('admin'))

    await user.click(screen.getByRole('button', { name: 'Actions for new@example.com' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Remove' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Remove new@example.com?' })
    await user.click(within(confirm).getByRole('button', { name: 'Remove' }))
    await waitFor(() => expect(db.state.users.some((u) => u.email === 'new@example.com')).toBe(false))
  })
})

describe('viewer role', () => {
  it('hides what a viewer cannot use', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/1')
    expect(await screen.findByRole('heading', { level: 1 })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Silence' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Full tracking' })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Agents/ })).not.toBeInTheDocument()
  })

  it('shows only the appearance and account settings to a viewer', async () => {
    db.state.role = 'viewer'
    renderApp('/settings?tab=users')
    expect(await screen.findByRole('tab', { name: 'Appearance' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Account' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Users' })).not.toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Server' })).not.toBeInTheDocument()
  })

  it('has no add buttons on the channels, checks and silences pages', async () => {
    db.state.role = 'viewer'
    const { unmount } = renderApp('/notifications')
    expect(await screen.findByRole('heading', { level: 1, name: 'Notifications' })).toBeInTheDocument()
    await screen.findAllByRole('listitem')
    expect(screen.queryByRole('button', { name: 'Add Channel' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^Send Test/ })).not.toBeInTheDocument()
    unmount()
    renderApp('/silences')
    expect(await screen.findByRole('heading', { level: 1, name: 'Silences' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'New Silence' })).not.toBeInTheDocument()
  })
})
