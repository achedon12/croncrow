import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { DEMO_ACCOUNT } from '../../mocks/fixtures'
import { ldapErrorKey } from '../../lib/ldap'

describe('LDAP sign-in', () => {
  it('signs in with the directory name and password', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'Corp Directory' }
    db.state.ldapLinked = true
    const user = userEvent.setup()
    renderApp('/login?next=/alerts')
    const form = await screen.findByRole('button', { name: 'Sign in with Corp Directory' })
    expect(screen.getByRole('button', { name: 'Corp Directory' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Username'), 'admin')
    await user.type(screen.getByLabelText('Password'), 'wrong password')
    await user.click(form)
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong username or password.')
    expect(db.state.signedIn).toBe(false)

    await user.clear(screen.getByLabelText('Password'))
    await user.type(screen.getByLabelText('Password'), DEMO_ACCOUNT.password)
    await user.click(form)
    await waitFor(() => expect(db.state.signedIn).toBe(true))
    expect(await screen.findByRole('heading', { name: 'Alerts', level: 1 })).toBeInTheDocument()
  })

  it('switches to the password form, and back', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'LDAP' }
    const user = userEvent.setup()
    renderApp('/login')
    await screen.findByLabelText('Username')
    await user.click(screen.getByRole('button', { name: 'Email and password' }))
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.queryByLabelText('Username')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Email and password' })).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByRole('button', { name: 'LDAP' }))
    expect(screen.getByLabelText('Username')).toBeInTheDocument()
  })

  it('shows only the LDAP form when password sign-in is off', async () => {
    db.state.signedIn = false
    db.state.auth = { password: false, sso: false, ldap: true, ldap_name: 'Active Directory' }
    renderApp('/login')
    expect(await screen.findByRole('button', { name: 'Sign in with Active Directory' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Email and password' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument()
  })

  it('explains a refusal after the password was right', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'LDAP' }
    db.state.ldapLinked = false
    const user = userEvent.setup()
    renderApp('/login')
    await user.type(await screen.findByLabelText('Username'), 'admin')
    await user.type(screen.getByLabelText('Password'), DEMO_ACCOUNT.password)
    await user.click(screen.getByRole('button', { name: 'Sign in with LDAP' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('A Croncrow account already uses this email.')
    // Unknown codes get the generic message.
    expect(ldapErrorKey('<b>x</b>')).toBe('ldap.error.failed')
    expect(ldapErrorKey(null)).toBe('ldap.error.failed')
    expect(ldapErrorKey('not_allowed')).toBe('login.ssoError.not_allowed')
  })

  it('asks for the second factor when the account has one', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'LDAP' }
    db.state.ldapLinked = true
    db.state.twoFactor.totp = true
    const user = userEvent.setup()
    renderApp('/login')
    await user.type(await screen.findByLabelText('Username'), 'admin')
    await user.type(screen.getByLabelText('Password'), DEMO_ACCOUNT.password)
    await user.click(screen.getByRole('button', { name: 'Sign in with LDAP' }))
    expect(await screen.findByRole('heading', { name: /two-step|second|verification/i })).toBeInTheDocument()
    expect(db.state.signedIn).toBe(false)
  })

  it('has no LDAP form without LDAP', async () => {
    db.state.signedIn = false
    renderApp('/login')
    expect(await screen.findByLabelText('Email')).toBeInTheDocument()
    expect(screen.queryByLabelText('Username')).not.toBeInTheDocument()
  })

  it('links the account from its settings, and unlinks it', async () => {
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'Corp LDAP' }
    const user = userEvent.setup()
    renderApp('/settings?tab=account')
    const panel = await screen.findByRole('region', { name: 'Corp LDAP account' })
    await user.type(within(panel).getByLabelText('Current password'), DEMO_ACCOUNT.password)
    await user.type(within(panel).getByLabelText('Username'), 'admin')
    await user.type(within(panel).getByLabelText('Corp LDAP password'), 'wrong')
    await user.click(within(panel).getByRole('button', { name: 'Link my Corp LDAP account' }))
    expect(await within(panel).findByText('Wrong username or password.')).toBeInTheDocument()
    await user.clear(within(panel).getByLabelText('Corp LDAP password'))
    await user.type(within(panel).getByLabelText('Corp LDAP password'), DEMO_ACCOUNT.password)
    await user.click(within(panel).getByRole('button', { name: 'Link my Corp LDAP account' }))
    await waitFor(() => expect(db.state.ldapLinked).toBe(true))
    expect(await within(panel).findByText('Your Corp LDAP account is linked: you can sign in with it.')).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Unlink' }))
    await waitFor(() => expect(db.state.ldapLinked).toBe(false))
  })

  it('shows linked accounts and lets an admin allow a link', async () => {
    db.state.auth = { password: true, sso: false, ldap: true, ldap_name: 'LDAP' }
    const oncall = db.state.users.find((u) => u.email === 'oncall@example.com')!
    Object.assign(oncall, { ldap_linked: true, ldap_dn: 'uid=oncall,ou=people,dc=example,dc=com', ldap_name: 'On Call' })
    const user = userEvent.setup()
    renderApp('/settings?tab=users')
    expect(await screen.findByText('On Call')).toBeInTheDocument()
    expect(screen.getByTitle('uid=oncall,ou=people,dc=example,dc=com')).toHaveTextContent('linked to LDAP · On Call')
    await user.click(screen.getByRole('button', { name: 'Actions for oncall@example.com' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Unlink LDAP' }))
    await waitFor(() => expect(oncall.ldap_linked).toBe(false))
    await user.click(screen.getByRole('button', { name: 'Actions for oncall@example.com' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Allow LDAP link' }))
    await waitFor(() => expect(oncall.ldap_link_allowed).toBe(true))
    expect(await screen.findByText(/links at its next LDAP sign-in/)).toBeInTheDocument()
  })
})
