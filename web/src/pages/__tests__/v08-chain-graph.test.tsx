import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { chainGraph } from '../../mocks/v08chaingraph'
import { filterGraph } from '../../lib/chainGraph'

const original = window.matchMedia

/** A screen at least this wide (or a phone, with `false`). */
function screenWide(wide: boolean) {
  window.matchMedia = ((query: string) => ({
    matches: wide && query.includes('min-width'),
    media: query,
    onchange: null,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia
}

describe('chains graph', () => {
  beforeEach(() => screenWide(true))
  afterEach(() => {
    window.matchMedia = original
  })

  it('draws every chain with its jobs, their latest run and links to them', async () => {
    const graph = chainGraph(db)
    renderApp('/chains?view=graph')
    const panel = await screen.findByRole('region', { name: 'Chains graph' })
    const figure = await within(panel).findByRole('figure', { name: 'Graph of the chains, from left to right' })
    const nodes = within(figure).getAllByTestId('chain-node')
    expect(nodes).toHaveLength(graph.nodes.length)
    const first = graph.nodes[0]!
    const node = within(figure).getByRole('link', { name: new RegExp(`^${first.label} on ${first.hostname}, latest run: `) })
    expect(node).toHaveAttribute('href', `/jobs/${first.id}`)
    // The status is written, not only coloured.
    expect(node.textContent).toMatch(/OK|Failing|Missed|Running|Unknown/)
    // Each chain: its window and state, in words for screen readers.
    expect(within(figure).getAllByRole('img', { name: / then .* within .*: / })).toHaveLength(graph.edges.length)
    expect(within(panel).getByRole('group', { name: 'Links' })).toHaveTextContent('Didn’t follow')
  })

  it('keeps only the broken chains on request', async () => {
    const user = userEvent.setup()
    const graph = chainGraph(db)
    const broken = filterGraph(graph, null, true)
    renderApp('/chains?view=graph')
    const panel = await screen.findByRole('region', { name: 'Chains graph' })
    await within(panel).findAllByTestId('chain-node')
    await user.click(within(panel).getByLabelText('Only broken chains'))
    if (broken.edges.length === 0) {
      expect(within(panel).getByText('No chain matches these filters.')).toBeInTheDocument()
    } else {
      expect(within(panel).getAllByTestId('chain-node')).toHaveLength(broken.nodes.length)
    }
  })

  it('shows a list on a phone, and on request', async () => {
    screenWide(false)
    renderApp('/chains?view=graph')
    const panel = await screen.findByRole('region', { name: 'Chains graph' })
    const list = await within(panel).findByTestId('chain-graph-list')
    expect(within(panel).queryByRole('figure')).not.toBeInTheDocument()
    expect(within(panel).queryByLabelText('Show as a list')).not.toBeInTheDocument()
    // The demo's chains make two groups: 3 jobs, then 2.
    expect(within(list).getByText('Group 1')).toBeInTheDocument()
    expect(within(list).getByText('Group 2')).toBeInTheDocument()
    expect(within(list).getAllByRole('link', { name: 'pg-backup.sh' })[0]).toHaveAttribute('href', '/jobs/10')
  })

  it('switches between the list and the graph, in the address', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/chains')
    await screen.findByRole('region', { name: 'Chains' })
    await user.click(screen.getByRole('radio', { name: 'Graph' }))
    expect(await screen.findByRole('region', { name: 'Chains graph' })).toBeInTheDocument()
    expect(router.state.location.search).toBe('?view=graph')
    await user.click(within(screen.getByRole('region', { name: 'Chains graph' })).getByLabelText('Show as a list'))
    expect(await screen.findByTestId('chain-graph-list')).toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'List' }))
    await waitFor(() => expect(router.state.location.search).toBe(''))
    expect(await screen.findByRole('region', { name: 'Chains' })).toBeInTheDocument()
  })
})

describe('chains graph filters', () => {
  it('keeps the chains of a host, either end', () => {
    const graph = chainGraph(db)
    const host = graph.nodes[0]!.host_id
    const kept = filterGraph(graph, host, false)
    expect(kept.edges.length).toBeGreaterThan(0)
    const jobs = new Map(graph.nodes.map((n) => [n.id, n]))
    for (const e of kept.edges) expect([jobs.get(e.upstream)!.host_id, jobs.get(e.downstream)!.host_id]).toContain(host)
    expect(new Set(kept.nodes.map((n) => n.id))).toEqual(new Set(kept.edges.flatMap((e) => [e.upstream, e.downstream])))
  })
})
