import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { DEFAULT_OUTPUT_PERIOD, outputSearchToParams, parseOutputSearch, searchable } from '../../lib/outputSearch'
import { compilePattern, matchLines } from '../../mocks/v09outputsearch'
import type { OutputSearchResult } from '../../lib/types'

const search = async (query: string) => (await (await fetch(`/api/search/output?${query}`)).json()) as OutputSearchResult

describe('output search helpers', () => {
  it('reads and writes the search in the URL', () => {
    const f = parseOutputSearch(new URLSearchParams('q=%20^ERROR%20&mode=regex&ignore_case=true&host=1&job=x&status=failed&period=90d&tag=Prod'))
    expect(f).toEqual({ q: ' ^ERROR ', mode: 'regex', ignore_case: true, host: 1, status: 'failed', period: '90d', tag: 'prod' })
    expect(outputSearchToParams(f)).toEqual({ q: ' ^ERROR ', mode: 'regex', ignore_case: 'true', host: '1', status: 'failed', period: '90d', tag: 'prod' })
    const words = parseOutputSearch(new URLSearchParams('q=%20disk%20&ignore_case=true&period=1y'))
    expect(words).toEqual({ q: 'disk', mode: 'text', ignore_case: false, period: DEFAULT_OUTPUT_PERIOD })
    expect(outputSearchToParams(words)).toEqual({ q: 'disk' })
    expect(searchable({ ...words, q: '"*"' })).toBe(false)
    expect(searchable({ ...words, q: '*', mode: 'regex' })).toBe(true)
  })

  it('refuses what RE2 refuses and marks the matching lines', () => {
    expect(compilePattern('(a)\\1', false)).toMatch(/invalid pattern/)
    expect(compilePattern('a(?=b)', false)).toMatch(/invalid pattern/)
    expect(compilePattern('(unclosed', false)).toMatch(/invalid pattern/)
    expect(compilePattern('a'.repeat(201), false)).toMatch(/200 characters/)
    const re = compilePattern('(?i)error \\d+', false) as RegExp
    const { lines, count } = matchLines('ok\n\u001b[31mERROR 42\u001b[0m and error 7\nok\nerror 8\n', re)
    expect(count).toBe(2)
    expect(lines[0]).toEqual({ line: 2, text: '\u0002ERROR 42\u0003 and \u0002error 7\u0003' })
  })
})

describe('output search', () => {
  it('finds lines with a regular expression and links them to the run', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/search/output?q=403%20Forb&mode=regex')
    expect(await screen.findByRole('heading', { level: 1, name: 'Output search' })).toBeInTheDocument()
    const results = await screen.findByRole('list', { name: 'Matching runs' })
    const run = within(results).getAllByRole('listitem')[0]!
    expect(within(run).getByRole('link', { name: 'sitemap-generate.sh' })).toHaveAttribute('href', expect.stringMatching(/^\/jobs\/2\?run=\d+$/))
    const line = within(run).getByRole('link', { name: 'Open line 7 in the run' })
    expect(line).toHaveAttribute('href', expect.stringMatching(/^\/jobs\/2\?run=\d+&line=7$/))
    expect(run.querySelector('mark')).toHaveTextContent('403 Forb')
    expect(screen.getByText(/runs and .* read/)).toBeInTheDocument()

    // Ignoring case is for regular expressions only.
    await user.click(screen.getByRole('checkbox', { name: 'Ignore case' }))
    expect(router.state.location.search).toBe('?q=403+Forb&mode=regex&ignore_case=true')
    await user.click(screen.getByRole('radio', { name: 'Words' }))
    expect(router.state.location.search).toBe('?q=403+Forb')
    expect(screen.queryByRole('checkbox', { name: 'Ignore case' })).not.toBeInTheDocument()

    // The line opens in the job's output, highlighted.
    await user.click((await screen.findAllByRole('link', { name: 'Open line 7 in the run' }))[0]!)
    await waitFor(() => expect(router.state.location.pathname).toBe('/jobs/2'))
    const viewer = await screen.findByRole('region', { name: 'Run output' }, { timeout: 3000 })
    await waitFor(() => expect(viewer.querySelector('[data-line="7"]')).toHaveAttribute('aria-current', 'location'))
  })

  it('says why a pattern is refused, and when results are partial', async () => {
    renderApp('/search/output?q=(unclosed&mode=regex')
    expect(await screen.findByText(/This search was refused: invalid pattern/)).toBeInTheDocument()

    const partial: OutputSearchResult = {
      query: 'x',
      mode: 'regex',
      runs: [
        {
          run_id: 7,
          job: { id: 2, host_id: 1, hostname: 'web-1', label: 'evil', type: 'cron' },
          started_at: new Date().toISOString(),
          status: 'failed',
          lines: [{ line: 3, text: '<img src=x onerror="alert(1)"> \u0002x\u0003' }],
          match_count: 9,
        },
      ],
      next_cursor: 7,
      truncated: true,
      reason: 'time',
      scanned_runs: 12,
      scanned_bytes: 2048,
    }
    server.use(http.get('/api/search/output', () => HttpResponse.json(partial)))
    renderApp('/search/output?q=x&mode=regex')
    expect(await screen.findByText('Partial results')).toBeInTheDocument()
    expect(screen.getByText(/stopped after 3 seconds/)).toBeInTheDocument()
    expect(screen.getByText('and 8 more matching lines')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continue the search' })).toBeInTheDocument()
    const results = screen.getByRole('list', { name: 'Matching runs' })
    expect(results.querySelector('img')).toBeNull()
    expect(within(results).getByText(/<img src=x/)).toBeInTheDocument()
  })

  it('shows another team’s runs to nobody outside it, in both modes', async () => {
    const other = db.state.teams.find((t) => t.name === 'Data')!
    expect((await search('q=Forbidden')).runs.some((r) => r.job.id === 2)).toBe(true)
    db.state.jobPatches[2] = { ...db.state.jobPatches[2], team_id: other.id }
    db.state.role = 'viewer'
    for (const query of ['q=Forbidden', 'q=Forbidden&mode=regex', 'q=.&mode=regex&period=all']) {
      const res = await search(query)
      expect(res.runs.some((r) => r.job.id === 2)).toBe(false)
    }
    // The viewer still searches the Default team's runs.
    expect((await search('q=entries&mode=regex')).runs.length).toBeGreaterThan(0)
  })

  it('pages through results and checks its input like the server', async () => {
    const first = await search('q=.&mode=regex&limit=2')
    expect(first.runs).toHaveLength(2)
    expect(first.next_cursor).toBe(first.runs[1]!.run_id)
    const next = await search(`q=.&mode=regex&limit=2&cursor=${first.next_cursor}`)
    expect(next.runs[0]!.run_id).toBeLessThan(first.next_cursor!)
    for (const bad of ['q=a&mode=glob', 'q=a&period=1y', 'q=a&status=done', 'q=a&job=x', 'q=a&limit=51', `q=${'a'.repeat(201)}`]) {
      expect((await fetch(`/api/search/output?${bad}`)).status).toBe(400)
    }
  })

  it('is in the command palette', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Command palette' })
    await user.type(within(dialog).getByRole('combobox'), 'timeout')
    await user.click(await within(dialog).findByRole('option', { name: /regular expression “timeout”/ }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/search/output'))
    expect(router.state.location.search).toBe('?q=timeout&mode=regex')
  })
})
