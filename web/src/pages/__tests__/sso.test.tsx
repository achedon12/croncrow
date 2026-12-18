import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('single sign-on', () => {
  it('offers the provider next to the password form, keeping where to go', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: true, sso_name: 'Authentik' }
    renderApp('/alerts')
    const button = await screen.findByRole('link', { name: 'Sign in with Authentik' })
    expect(button).toHaveAttribute('href', '/api/oidc/login?next=%2Falerts')
    expect(screen.getByText('or')).toBeInTheDocument()
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Sign In' })).toBeInTheDocument()
  })

  it('shows only the button when password sign-in is off', async () => {
    db.state.signedIn = false
    db.state.auth = { password: false, sso: true, sso_name: 'Authelia' }
    renderApp('/login?next=//evil.example.com')
    const button = await screen.findByRole('link', { name: 'Sign in with Authelia' })
    expect(button).toHaveAttribute('href', '/api/oidc/login?next=%2F')
    expect(screen.getByText('Sign in with your organization’s account.')).toBeInTheDocument()
    expect(screen.queryByLabelText('Email')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Sign In' })).not.toBeInTheDocument()
  })

  it('has no button without single sign-on', async () => {
    db.state.signedIn = false
    renderApp('/login')
    expect(await screen.findByLabelText('Email')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: /Sign in with/ })).not.toBeInTheDocument()
  })

  it('explains why a sign-in came back', async () => {
    db.state.signedIn = false
    db.state.auth = { password: true, sso: true, sso_name: 'Authentik' }
    const { unmount } = renderApp('/login?sso_error=not_allowed')
    expect(await screen.findByRole('alert')).toHaveTextContent('This account isn’t allowed to sign in to Croncrow.')
    unmount()

    const second = renderApp('/login?sso_error=expired')
    expect(await screen.findByRole('alert')).toHaveTextContent('This sign-in took too long or was started in another browser.')
    second.unmount()

    const third = renderApp('/login?sso_error=rate_limited')
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts')
    third.unmount()

    // An unknown code shows the generic message, never the code itself.
    renderApp('/login?sso_error=%3Cb%3Eprovider%20says%20hi%3C%2Fb%3E')
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Single sign-on failed')
    expect(alert).not.toHaveTextContent('provider says hi')
  })

  it('refuses a password when password sign-in is off', async () => {
    db.state.auth = { password: false, sso: true, sso_name: 'Authelia' }
    const response = await fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: db.state.email, password: db.state.password }),
    })
    expect(response.status).toBe(403)
  })

  it('adds an account without a password', async () => {
    db.state.auth = { password: true, sso: true, sso_name: 'Authentik' }
    const user = userEvent.setup()
    renderApp('/settings?tab=users')
    await user.click(await screen.findByRole('button', { name: 'Add a user' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a user' })
    expect(within(dialog).getByText('Optional: without one, the account signs in through single sign-on only.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Email'), 'sso@example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Add a user' }))
    await waitFor(() => expect(db.state.users.at(-1)).toMatchObject({ email: 'sso@example.com', has_password: false }))
    expect(await screen.findByText('sso@example.com')).toBeInTheDocument()
  })

  it('still needs a password without single sign-on', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=users')
    await user.click(await screen.findByRole('button', { name: 'Add a user' }))
    const dialog = await screen.findByRole('dialog', { name: 'Add a user' })
    await user.type(within(dialog).getByLabelText('Email'), 'nopass@example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Add a user' }))
    expect(within(dialog).getByText('Use at least 10 characters.')).toBeInTheDocument()
    expect(db.state.users.some((u) => u.email === 'nopass@example.com')).toBe(false)
  })
})
