import { describe, expect, it } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, resetMockServer, server } from '../../test/server'
import { DEMO_ACCOUNT } from '../../mocks/fixtures'

describe('setup and sign-in', () => {
  it('sends a fresh install to the setup page and signs in after it', async () => {
    resetMockServer({ ready: false })
    const user = userEvent.setup()
    const { router } = renderApp('/jobs')
    expect(await screen.findByRole('heading', { name: 'Welcome to Croncrow' })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe('/setup')

    await user.type(screen.getByLabelText('Setup token'), 'not-the-token')
    await user.type(screen.getByLabelText('Email'), 'me@example.com')
    await user.type(screen.getByLabelText('Password'), 'short')
    await user.type(screen.getByLabelText('Confirm password'), 'short')
    await user.click(screen.getByRole('button', { name: 'Create Account' }))
    expect(await screen.findByText('Use at least 10 characters.')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toHaveFocus()

    await user.clear(screen.getByLabelText('Password'))
    await user.type(screen.getByLabelText('Password'), 'long enough password')
    await user.click(screen.getByRole('button', { name: 'Create Account' }))
    expect(await screen.findByText('The two passwords don’t match.')).toBeInTheDocument()

    await user.clear(screen.getByLabelText('Confirm password'))
    await user.type(screen.getByLabelText('Confirm password'), 'long enough password')
    await user.click(screen.getByRole('button', { name: 'Create Account' }))
    expect(await screen.findByText('This setup token is not valid. Copy it again from the server log.')).toBeInTheDocument()
    expect(screen.getByLabelText('Setup token')).toHaveFocus()
    expect(db.state.setupDone).toBe(false)

    await user.clear(screen.getByLabelText('Setup token'))
    await user.type(screen.getByLabelText('Setup token'), db.state.setupToken)
    await user.click(screen.getByRole('button', { name: 'Create Account' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Overview' })).toBeInTheDocument()
    expect(db.state.email).toBe('me@example.com')
  })

  it('takes the setup token from the link in the server log, then hides it', async () => {
    resetMockServer({ ready: false })
    window.history.replaceState(null, '', `/setup?token=${db.state.setupToken}`)
    renderApp(`/setup?token=${db.state.setupToken}`)
    expect(await screen.findByLabelText('Setup token')).toHaveValue(db.state.setupToken)
    expect(screen.getByText('docker logs croncrow')).toBeInTheDocument()
    expect(window.location.search).toBe('')
  })

  it('redirects to the login page when there is no session, then back', async () => {
    db.state.signedIn = false
    const user = userEvent.setup()
    const { router } = renderApp('/alerts')
    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeInTheDocument()
    expect(router.state.location.search).toBe('?next=%2Falerts')

    await user.type(screen.getByLabelText('Email'), db.state.email)
    await user.type(screen.getByLabelText('Password'), 'wrong')
    await user.click(screen.getByRole('button', { name: 'Sign In' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Wrong email or password.')

    await user.clear(screen.getByLabelText('Password'))
    await user.type(screen.getByLabelText('Password'), DEMO_ACCOUNT.password)
    await user.click(screen.getByRole('button', { name: 'Sign In' }))
    expect(await screen.findByRole('heading', { level: 1, name: 'Alerts' })).toBeInTheDocument()
  })

  it('explains rate limiting', async () => {
    db.state.signedIn = false
    server.use(http.post('/api/login', () => HttpResponse.json({ error: 'slow down' }, { status: 429 })))
    const user = userEvent.setup()
    renderApp('/login')
    await user.type(await screen.findByLabelText('Email'), 'a@b.c')
    await user.type(screen.getByLabelText('Password'), 'whatever-123')
    await user.click(screen.getByRole('button', { name: 'Sign In' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts')
  })

  it('goes to the login page when the session expires in the middle of the app', async () => {
    const { router } = renderApp('/hosts')
    expect(await screen.findByRole('heading', { level: 1, name: 'Hosts' })).toBeInTheDocument()
    db.state.signedIn = false
    await router.navigate('/jobs')
    await waitFor(() => expect(router.state.location.pathname).toBe('/login'))
    expect(router.state.location.search).toContain('expired=1')
    expect(await screen.findByText('Your session ended. Sign in again to continue.')).toBeInTheDocument()
  })

  it('ignores an outside "next" address', async () => {
    db.state.signedIn = false
    const user = userEvent.setup()
    const { router } = renderApp('/login?next=//evil.example.com')
    await user.type(await screen.findByLabelText('Email'), db.state.email)
    await user.type(screen.getByLabelText('Password'), DEMO_ACCOUNT.password)
    await user.click(screen.getByRole('button', { name: 'Sign In' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/'))
  })
})
