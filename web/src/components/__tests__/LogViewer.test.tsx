import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '../../test/render'
import { LogViewer } from '../LogViewer'

const OUTPUT = 'starting\n\u001b[31merror: disk full\u001b[0m\nretrying\nerror again\n'

describe('LogViewer', () => {
  afterEach(() => vi.restoreAllMocks())

  it('numbers the lines and keeps the ANSI colours', () => {
    renderWithProviders(<LogViewer output={OUTPUT} truncated={false} size={OUTPUT.length} />)
    expect(screen.getByText('4 lines')).toBeInTheDocument()
    expect(screen.getByText('error: disk full')).toHaveClass('ansi-red-fg')
    expect(screen.getByRole('region', { name: 'Run output' })).toHaveTextContent(/1starting2error: disk full3retrying4error again/)
  })

  it('toggles wrapping and full screen, and leaves full screen with Escape', async () => {
    const user = userEvent.setup()
    renderWithProviders(<LogViewer output={OUTPUT} truncated={false} size={10} />)
    const wrap = screen.getByRole('button', { name: 'Wrap lines' })
    expect(wrap).toHaveAttribute('aria-pressed', 'true')
    await user.click(wrap)
    expect(wrap).toHaveAttribute('aria-pressed', 'false')

    await user.click(screen.getByRole('button', { name: 'Full screen' }))
    expect(screen.getByRole('button', { name: 'Exit full screen' })).toBeInTheDocument()
    expect(document.body.style.overflow).toBe('hidden')
    await user.keyboard('{Escape}')
    expect(screen.getByRole('button', { name: 'Full screen' })).toBeInTheDocument()
    expect(document.body.style.overflow).toBe('')
  })

  it('downloads the output as plain text, without colour codes', async () => {
    const user = userEvent.setup()
    let blob: Blob | undefined
    URL.createObjectURL = vi.fn((value: Blob) => {
      blob = value
      return 'blob:output'
    })
    URL.revokeObjectURL = vi.fn()
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.download).toBe('backup-run-7.txt')
    })
    renderWithProviders(<LogViewer output={OUTPUT} truncated={false} size={10} fileName="backup run 7" />)
    await user.click(screen.getByRole('button', { name: 'Download as .txt' }))
    expect(click).toHaveBeenCalledOnce()
    expect(await blob!.text()).toBe('starting\nerror: disk full\nretrying\nerror again\n')
  })

  it('highlights matches and counts them', async () => {
    const user = userEvent.setup()
    const { container } = renderWithProviders(<LogViewer output={OUTPUT} truncated={false} size={10} />)
    await user.type(screen.getByLabelText('Search output'), 'error')
    expect(screen.getByText('1 of 2')).toBeInTheDocument()
    expect(container.querySelectorAll('mark')).toHaveLength(2)
    await user.keyboard('{Enter}')
    expect(screen.getByText('2 of 2')).toBeInTheDocument()
  })
})
