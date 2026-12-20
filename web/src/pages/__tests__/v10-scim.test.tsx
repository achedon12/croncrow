import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('SCIM provisioning', () => {
  it('shows the base URL, creates a token shown once and revokes it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=provisioning')
    expect(await screen.findByRole('heading', { name: 'Provisioning (SCIM)' })).toBeInTheDocument()
    expect(screen.getByTestId('scim-base-url').textContent).toMatch(/\/scim\/v2$/)
    expect(await screen.findByText('Entra ID')).toBeInTheDocument()
    expect(screen.getByText('On')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Create a SCIM token' }))
    const dialog = await screen.findByRole('dialog', { name: 'Create a SCIM token' })
    await user.click(within(dialog).getByRole('button', { name: 'Create a SCIM token' }))
    expect(await within(dialog).findByText('Required.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'Okta')
    await user.click(within(dialog).getByRole('button', { name: 'Create a SCIM token' }))
    const created = await screen.findByRole('dialog', { name: 'SCIM token created' })
    expect(within(created).getByTestId('scim-token').textContent).toMatch(/^ccscim_[\w-]{32}$/)
    expect(db.state.audit[0]).toMatchObject({ action: 'scim_token.create', target: 'Okta' })
    await user.click(within(created).getByRole('button', { name: 'Done' }))
    expect(screen.queryByText(/^ccscim_[\w-]{32}$/)).not.toBeInTheDocument()

    await user.click(await screen.findByRole('button', { name: /Revoke .*Okta/ }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Revoke' }))
    expect(await screen.findByText('SCIM token revoked')).toBeInTheDocument()
    await waitFor(() => expect(db.state.scim?.tokens).toHaveLength(1))
  })

  it('edits the group mappings and the admin group, and lists what was provisioned', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=provisioning')
    const group = await screen.findByDisplayValue('Croncrow Platform')
    expect(await screen.findByText('1 account')).toBeInTheDocument()
    expect(screen.getByText('dev-team@example.com')).toBeInTheDocument()
    expect(await screen.findByText('1 member')).toBeInTheDocument()

    await user.clear(group)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('A group name is 1 to 256 characters long.')).toBeInTheDocument()
    await user.type(group, 'Croncrow Ops')
    await user.click(screen.getByRole('button', { name: 'Add a mapping' }))
    const inputs = screen.getAllByPlaceholderText('displayName, externalId or id')
    await user.type(inputs[1]!, 'croncrow ops')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('A group is mapped to the same team twice.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove the mapping of croncrow ops' }))
    await user.type(screen.getByLabelText('Admin group'), 'Croncrow Admins')
    expect(screen.getByText(/provisioned server admins who are not in this group become members/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Group mappings saved')).toBeInTheDocument()
    expect(db.state.scim).toMatchObject({ admin_group: 'Croncrow Admins', mappings: [{ group: 'Croncrow Ops', role: 'editor' }] })
    expect(db.state.audit[0]).toMatchObject({ action: 'scim.mappings' })
  })

  it('marks provisioned and disabled accounts, and lets an admin disable and enable one', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=users')
    const row = (await screen.findByText('dev-team@example.com')).closest('li')!
    expect(within(row).getByText('SCIM')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: /dev-team@example.com/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Disable the account' }))
    expect(await screen.findByText('dev-team@example.com is disabled')).toBeInTheDocument()
    expect(await within(row).findByText('Disabled by an admin')).toBeInTheDocument()
    expect(db.state.users.find((u) => u.id === 3)).toMatchObject({ disabled: true, disabled_by: 'admin' })
    await user.click(within(row).getByRole('button', { name: /dev-team@example.com/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Enable the account' }))
    expect(await screen.findByText('dev-team@example.com is enabled again')).toBeInTheDocument()
    expect(db.state.users.find((u) => u.id === 3)?.disabled).toBeFalsy()
  })

  it('hides the tab from members', async () => {
    db.state.role = 'viewer'
    renderApp('/settings?tab=provisioning')
    expect(await screen.findByRole('tab', { name: 'Appearance' })).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Provisioning' })).not.toBeInTheDocument()
  })
})
