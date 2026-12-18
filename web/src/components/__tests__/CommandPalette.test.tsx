import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('command palette', () => {
  it('opens with Ctrl+K, finds a job and opens it with Enter', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Command palette' })
    const input = within(dialog).getByRole('combobox', { name: 'Search' })
    expect(input).toHaveFocus()
    await user.type(input, 'vacuumdb')
    const option = await within(dialog).findByRole('option', { name: /^vacuumdb/ }, { timeout: 3000 })
    await waitFor(() => expect(option).toHaveAttribute('aria-selected', 'true'))
    await user.keyboard('{Enter}')
    await waitFor(() => expect(router.state.location.pathname).toBe('/jobs/11'))
  })

  it('switches the mode from the keyboard', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await user.click(await screen.findByRole('button', { name: 'Search jobs, hosts and pages' }))
    const dialog = await screen.findByRole('dialog', { name: 'Command palette' })
    await user.type(within(dialog).getByRole('combobox'), 'dark')
    await user.click(await within(dialog).findByRole('option', { name: /Switch to dark mode/ }))
    expect(document.documentElement.dataset.mode).toBe('dark')
  })
})
