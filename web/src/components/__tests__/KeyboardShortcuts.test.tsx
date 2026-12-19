import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('keyboard shortcuts', () => {
  afterEach(() => vi.restoreAllMocks())

  it('opens the help with "?", lists the shortcuts and closes with Escape', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('?')
    const dialog = await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })
    expect(within(dialog).getByText('Next item')).toBeInTheDocument()
    expect(within(dialog).getByRole('heading', { name: 'Go to a page' })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument())
  })

  it('goes to a page with "g" then a letter, and announces the waiting sequence', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('g')
    expect(screen.getByText('Go to: press o for the overview, j for jobs or h for hosts.')).toBeInTheDocument()
    await user.keyboard('j')
    await waitFor(() => expect(router.state.location.pathname).toBe('/jobs'))
    await user.keyboard('gh')
    await waitFor(() => expect(router.state.location.pathname).toBe('/hosts'))
    await user.keyboard('go')
    await waitFor(() => expect(router.state.location.pathname).toBe('/'))
  })

  it('does nothing while typing in a field, nor with Ctrl', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs')
    const search = await screen.findByRole('searchbox', { name: /search/i })
    await user.click(search)
    await user.keyboard('gh?')
    expect(search).toHaveValue('gh?')
    expect(router.state.location.pathname).toBe('/jobs')
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).not.toBeInTheDocument()
  })

  it('focuses the page search with "/", and moves in the list with j and k', async () => {
    // jsdom has no layout; every element counts as visible.
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue([{}] as unknown as DOMRectList)
    const user = userEvent.setup()
    renderApp('/jobs')
    const search = await screen.findByRole('searchbox', { name: /search/i })
    await screen.findAllByRole('link', { name: 'vacuumdb' })
    await user.keyboard('/')
    expect(search).toHaveFocus()
    search.blur()
    const items = [...document.querySelectorAll<HTMLElement>('main [data-shortcut-item]')]
    expect(items.length).toBeGreaterThan(2)
    await user.keyboard('j')
    expect(items[0]).toHaveFocus()
    await user.keyboard('jj')
    expect(items[2]).toHaveFocus()
    await user.keyboard('k')
    expect(items[1]).toHaveFocus()
  })

  it('opens the help from the command palette', async () => {
    const user = userEvent.setup()
    renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('{Control>}k{/Control}')
    const palette = await screen.findByRole('dialog', { name: 'Command palette' })
    await user.type(within(palette).getByRole('combobox'), 'shortcuts')
    await user.click(await within(palette).findByRole('option', { name: /Keyboard shortcuts/ }))
    expect(await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
  })
})
