import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('personal notification preferences', () => {
  it('saves severities, tags and quiet hours, and asks to confirm the address before emailing it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=notifications')
    const panel = await screen.findByRole('region', { name: 'What reaches me' })
    expect(await within(panel).findByText(/You haven’t chosen yet/)).toBeInTheDocument()

    await user.click(within(panel).getByRole('checkbox', { name: /Recoveries/ }))
    await user.click(within(panel).getByRole('switch', { name: 'Quiet hours' }))
    expect(within(panel).getByLabelText('From')).toHaveValue('22:00')
    await user.click(within(panel).getByRole('switch', { name: 'Also send them to my email' }))
    expect(within(panel).getByText(/isn’t confirmed yet/)).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Your notification preferences are saved.')).toBeInTheDocument()
    expect(within(panel).queryByText(/You haven’t chosen yet/)).not.toBeInTheDocument()
    expect(within(panel).getByRole('checkbox', { name: /Recoveries/ })).not.toBeChecked()

    await user.click(within(panel).getByRole('button', { name: 'Send the confirmation link' }))
    expect(await within(panel).findByRole('button', { name: 'Link sent: check your inbox' })).toBeDisabled()
  })
})
