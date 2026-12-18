import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { DEMO_ACCOUNT } from '../../mocks/fixtures'

const PASSWORD = DEMO_ACCOUNT.password

describe('two-factor authentication', () => {
  it('sets up an authenticator app and shows the recovery codes once', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=account')
    const panel = await screen.findByRole('region', { name: 'Two-factor authentication' })
    expect(await within(panel).findByText('Off')).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Set up' }))
    let dialog = await screen.findByRole('dialog', { name: 'Set up an authenticator app' })
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(within(dialog).getByText('Required.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Current password'), 'not the password')
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    expect(await within(dialog).findByText('The current password is wrong.')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText('Current password'))
    await user.type(within(dialog).getByLabelText('Current password'), PASSWORD)
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))

    dialog = await screen.findByRole('dialog', { name: 'Set up an authenticator app' })
    expect(await within(dialog).findByRole('img', { name: 'QR code for the authenticator app' })).toBeInTheDocument()
    expect(within(dialog).getByText('JBSW Y3DP EHPK 3PXP JBSW Y3DP EHPK 3PXP')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Code from the app'), '000000')
    await user.click(within(dialog).getByRole('button', { name: 'Turn on' }))
    expect(await within(dialog).findByText(/That code didn’t work/)).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText('Code from the app'))
    await user.type(within(dialog).getByLabelText('Code from the app'), '123456')
    await user.click(within(dialog).getByRole('button', { name: 'Turn on' }))

    const codes = await screen.findByRole('dialog', { name: 'Save your recovery codes' })
    expect(within(codes).getAllByRole('listitem')).toHaveLength(10)
    await user.click(within(codes).getByRole('button', { name: 'I’ve saved them' }))
    await waitFor(() => expect(within(panel).getByText('On')).toBeInTheDocument())
    expect(within(panel).getByText('10 codes left, for when your phone or key isn’t at hand.')).toBeInTheDocument()
    expect(db.state.twoFactor.totp).toBe(true)
  })

  it('asks for the second factor after the password, with a recovery code as a way out', async () => {
    const user = userEvent.setup()
    db.state.signedIn = false
    db.state.twoFactor = { totp: true, pending: false, passkeys: [], codes: ['abcde-fghjk'], loginPending: false }
    renderApp('/alerts')
    await user.type(await screen.findByLabelText('Email'), DEMO_ACCOUNT.email)
    await user.type(screen.getByLabelText('Password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Sign In' }))

    expect(await screen.findByRole('heading', { name: 'Two-step sign-in' })).toBeInTheDocument()
    expect(db.state.signedIn).toBe(false)
    await user.type(screen.getByLabelText('Authentication code'), '000000')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(await screen.findByText(/That code didn’t work/)).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Use a recovery code' }))
    await user.type(screen.getByLabelText('Recovery code'), 'ABCDE FGHJK')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(await screen.findByRole('heading', { name: 'Alerts', level: 1 })).toBeInTheDocument()
    expect(db.state.twoFactor.codes).toHaveLength(0)
  })

  it('goes back to the password when the pending sign-in expired', async () => {
    const user = userEvent.setup()
    db.state.signedIn = false
    db.state.twoFactor = { totp: true, pending: false, passkeys: [], codes: [], loginPending: false }
    renderApp('/login')
    await user.type(await screen.findByLabelText('Email'), DEMO_ACCOUNT.email)
    await user.type(screen.getByLabelText('Password'), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Sign In' }))
    await screen.findByLabelText('Authentication code')
    db.state.twoFactor.loginPending = false
    await user.type(screen.getByLabelText('Authentication code'), '123456')
    await user.click(screen.getByRole('button', { name: 'Verify' }))
    expect(await screen.findByText('The sign-in took too long. Enter your password again.')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
  })

  it('locks the app on the setup until a second factor exists when the server requires it', async () => {
    const user = userEvent.setup()
    db.state.settings.require_2fa = true
    renderApp('/jobs')
    expect(await screen.findByRole('heading', { name: 'Set up two-factor authentication', level: 1 })).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Main' })).not.toBeInTheDocument()
    const panel = screen.getByRole('region', { name: 'Two-factor authentication' })
    expect(await within(panel).findByText(/This server requires two-factor authentication/)).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Set up' }))
    let dialog = await screen.findByRole('dialog', { name: 'Set up an authenticator app' })
    await user.type(within(dialog).getByLabelText('Current password'), PASSWORD)
    await user.click(within(dialog).getByRole('button', { name: 'Continue' }))
    dialog = await screen.findByRole('dialog', { name: 'Set up an authenticator app' })
    await user.type(await within(dialog).findByLabelText('Code from the app'), '123456')
    await user.click(within(dialog).getByRole('button', { name: 'Turn on' }))
    await user.click(await screen.findByRole('button', { name: 'I’ve saved them' }))
    expect(await screen.findByRole('heading', { name: 'Jobs', level: 1 })).toBeInTheDocument()
  })

  it('lets admins require it once theirs is set up, and reset someone else’s', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const security = await screen.findByRole('region', { name: 'Sign-in security' })
    await user.click(within(security).getByRole('switch', { name: /Require two-factor authentication/ }))
    expect(await within(security).findByText(/Set up two-factor authentication on your own account first/)).toBeInTheDocument()
    db.state.twoFactor.totp = true
    await user.click(within(security).getByRole('switch', { name: /Require two-factor authentication/ }))
    await waitFor(() => expect(db.state.settings.require_2fa).toBe(true))

    await user.click(screen.getByRole('tab', { name: 'Users' }))
    const row = (await screen.findByText('oncall@example.com')).closest('li')!
    expect(within(row).getByText('2FA')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: /Actions for oncall@example.com/ }))
    await user.click(await screen.findByRole('menuitem', { name: 'Reset two-factor' }))
    const confirm = await screen.findByRole('alertdialog', { name: /Reset two-factor authentication of oncall@example.com/ })
    await user.click(within(confirm).getByRole('button', { name: 'Reset two-factor' }))
    await waitFor(() => expect(within(row).queryByText('2FA')).not.toBeInTheDocument())
  })
})
