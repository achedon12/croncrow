import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

/** Pretends the window is wide (or not), for the side-by-side layout. */
function viewport(wide: boolean) {
  vi.spyOn(window, 'matchMedia').mockImplementation(
    (query: string) =>
      ({
        matches: wide && query.includes('min-width'),
        media: query,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      }) as unknown as MediaQueryList,
  )
}

describe('run comparison', () => {
  afterEach(() => vi.restoreAllMocks())

  it('compares a failed run with a successful one, picked in the history', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs/2')
    const history = await screen.findByRole('region', { name: 'Run history' })
    await user.click(within(history).getByRole('button', { name: 'Compare' }))
    expect(within(history).getByRole('button', { name: 'Compare' })).toHaveAttribute('aria-pressed', 'true')
    // The run on screen is already picked.
    expect(await screen.findByText('Pick one more run to compare.')).toBeInTheDocument()
    const boxes = within(history).getAllByRole('checkbox')
    expect(boxes[0]).toBeChecked()
    await user.click(within(history).getAllByRole('checkbox', { name: /Succeeded/ })[0]!)
    expect(router.state.location.search).toMatch(/compare=\d+%2C\d+|compare=\d+,\d+/)

    expect(await screen.findByRole('heading', { name: 'Output comparison' })).toBeInTheDocument()
    const diff = await screen.findByRole('region', { name: 'Differences between the two outputs' })
    // The newer run failed: its error lines are added, the older run's success lines removed. Colours are gone.
    const added = within(diff).getByText(/403 Forbidden/)
    expect(added.closest('div')).toHaveClass('bg-success-soft')
    expect(added.textContent).not.toContain('\u001b')
    expect(within(diff).getByText(/Sitemaps submitted/).closest('div')).toHaveClass('bg-danger-soft')
    expect(screen.getByText(/lines added/)).toBeInTheDocument()
    expect(screen.getByText(/lines removed/)).toBeInTheDocument()
    expect(within(diff).getAllByText('Added:').length).toBeGreaterThan(0)
  })

  it('shows two columns on a wide screen', async () => {
    viewport(true)
    const runs = db.runsOf(2)
    renderApp(`/jobs/2?compare=${runs[3]!.id},${runs[0]!.id}`)
    const diff = await screen.findByRole('region', { name: 'Differences between the two outputs' })
    expect(screen.getByText(`Run #${runs[3]!.id}`)).toBeInTheDocument()
    expect(screen.getByText(`Run #${runs[0]!.id}`)).toBeInTheDocument()
    expect(diff.querySelector('.grid-cols-2')).not.toBeNull()
  })

  it('says when two outputs are identical', async () => {
    const runs = db.runsOf(2).filter((run) => run.status === 'success')
    renderApp(`/jobs/2?compare=${runs[0]!.id},${runs[1]!.id}`)
    expect(await screen.findByText('The two outputs are identical (colours aside).')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Differences between the two outputs' })).not.toBeInTheDocument()
  })

  it('warns that a truncated output is compared in part', async () => {
    const runs = db.runsOf(1)
    renderApp(`/jobs/1?compare=${runs[2]!.id},${runs[3]!.id}`)
    expect(await screen.findByText(new RegExp(`output of run #${runs[2]!.id} was cut at 256\\sKB`))).toBeInTheDocument()
  })

  it('explains runs without output', async () => {
    const runs = db.runsOf(11)
    renderApp(`/jobs/11?compare=${runs[0]!.id},${runs[1]!.id}`)
    expect(await screen.findByText('Neither run has any output to compare.')).toBeInTheDocument()
  })

  it('folds long unchanged stretches and opens them on request, in one column on phones', async () => {
    viewport(false)
    const user = userEvent.setup()
    const runs = db.runsOf(5)
    const lines = Array.from({ length: 30 }, (_, i) => `line ${i}`)
    runs[0]!.output = lines.join('\n')
    runs[1]!.output = lines.map((line, i) => (i === 20 ? 'line twenty' : line)).join('\n')
    renderApp(`/jobs/5?compare=${runs[0]!.id},${runs[1]!.id}`)
    const diff = await screen.findByRole('region', { name: 'Differences between the two outputs' })
    expect(within(diff).queryByText('line 2')).not.toBeInTheDocument()
    await user.click(within(diff).getByRole('button', { name: 'Show 17 unchanged lines' }))
    await waitFor(() => expect(within(diff).getByText('line 2')).toBeInTheDocument())
    expect(diff.querySelector('.grid-cols-2')).toBeNull()

  })

  it('leaves compare mode with the same button', async () => {
    const user = userEvent.setup()
    const runs = db.runsOf(2)
    const { router } = renderApp(`/jobs/2?compare=${runs[0]!.id},${runs[1]!.id}`)
    const history = await screen.findByRole('region', { name: 'Run history' })
    await user.click(within(history).getByRole('button', { name: 'Compare' }))
    expect(router.state.location.search).not.toContain('compare')
    expect(await screen.findByRole('region', { name: 'Run output' })).toBeInTheDocument()
  })
})
