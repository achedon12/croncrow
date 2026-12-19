import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { liveTiming, usageLimitError } from '../../mocks/v07live'
import { buildTrend } from '../../mocks/v05'

/**
 * jsdom has no EventSource: a small one over fetch, enough for the live view
 * (named events, ids sent back as Last-Event-ID, close).
 */
class FetchEventSource extends EventTarget {
  static readonly CONNECTING = 0
  static readonly OPEN = 1
  static readonly CLOSED = 2
  static opened: string[] = []
  readyState = 0
  onopen: ((event: Event) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  private controller = new AbortController()

  constructor(url: string) {
    super()
    FetchEventSource.opened.push(url)
    void this.run(new URL(url, window.location.href).toString())
  }

  private async run(url: string) {
    try {
      const response = await fetch(url, { signal: this.controller.signal, headers: { Accept: 'text/event-stream' } })
      if (!response.ok || !response.headers.get('Content-Type')?.startsWith('text/event-stream') || !response.body) throw new Error('refused')
      this.readyState = 1
      this.onopen?.(new Event('open'))
      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        let cut
        while ((cut = buffer.indexOf('\n\n')) >= 0) {
          const block = buffer.slice(0, cut)
          buffer = buffer.slice(cut + 2)
          let type = 'message'
          const data: string[] = []
          for (const line of block.split('\n')) {
            if (line.startsWith('event: ')) type = line.slice(7)
            else if (line.startsWith('data: ')) data.push(line.slice(6))
          }
          if (data.length && this.readyState !== 2) this.dispatchEvent(new MessageEvent(type, { data: data.join('\n') }))
        }
      }
    } catch {
      if (this.readyState !== 2) {
        this.readyState = 2
        this.onerror?.(new Event('error'))
      }
    }
  }

  close() {
    this.readyState = 2
    this.controller.abort()
  }
}

const original = globalThis.EventSource
beforeAll(() => {
  globalThis.EventSource = FetchEventSource as unknown as typeof EventSource
  liveTiming.step = 20
})
afterAll(() => {
  globalThis.EventSource = original
  liveTiming.step = 450
})
afterEach(() => {
  FetchEventSource.opened = []
})

describe('live output', () => {
  it('streams a running fully tracked run, then shows how it ended', async () => {
    renderApp('/jobs/12')
    const panel = await screen.findByRole('region', { name: 'Live output' })
    expect(FetchEventSource.opened[0]).toMatch(/^\/api\/runs\/\d+\/live$/)
    expect(within(panel).getByRole('button', { name: 'Follow' })).toHaveAttribute('aria-pressed', 'true')
    expect(await within(panel).findByText(/replication healthy/, {}, { timeout: 3000 })).toBeInTheDocument()
    expect(await within(panel).findByText('Finished with exit code 0', {}, { timeout: 3000 })).toBeInTheDocument()
    // The run is stored as finished: the history and the job follow.
    await waitFor(() => expect(screen.queryByText('Running…')).not.toBeInTheDocument())
    expect(within(panel).getByRole('button', { name: 'View the run' })).toBeInTheDocument()
  })

  it('stops following when asked, and closes once the run ended', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/12')
    const panel = await screen.findByRole('region', { name: 'Live output' })
    const follow = within(panel).getByRole('button', { name: 'Follow' })
    await user.click(follow)
    expect(follow).toHaveAttribute('aria-pressed', 'false')
    await within(panel).findByText('Finished with exit code 0', {}, { timeout: 3000 })
    await user.click(within(panel).getByRole('button', { name: 'Close the live output' }))
    expect(screen.queryByRole('region', { name: 'Live output' })).not.toBeInTheDocument()
  })

  it('is not shown for a job without a running fully tracked run', async () => {
    renderApp('/jobs/10')
    await screen.findByRole('region', { name: 'Run history' })
    expect(screen.queryByRole('region', { name: 'Live output' })).not.toBeInTheDocument()
    expect(FetchEventSource.opened).toHaveLength(0)
  })

  it('answers a finished run with its end at once, and an unknown one with 404', async () => {
    const run = db.runsOf(10)[0]!
    const done = await fetch(new URL(`/api/runs/${run.id}/live`, window.location.href))
    expect(done.headers.get('Content-Type')).toBe('text/event-stream')
    expect(await done.text()).toContain(`event: end\ndata: {"status":"${run.status}"`)
    const missing = await fetch(new URL('/api/runs/999999/live', window.location.href))
    expect(missing.status).toBe(404)
  })
})

describe('resource usage', () => {
  it('charts CPU time, memory and disk I/O, and shows them on each run', async () => {
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Resource usage' })
    const charts = await within(panel).findByTestId('usage-charts')
    for (const title of ['CPU time', 'Peak memory', 'Disk read', 'Disk write']) expect(within(charts).getByText(title)).toBeInTheDocument()
    const usage = await screen.findByTestId('run-usage')
    expect(within(usage).getByText('Peak memory')).toBeInTheDocument()
    expect(within(usage).getAllByText(/MB$/).length).toBeGreaterThan(0)
  })

  it('says when a job has no measurements', async () => {
    renderApp('/jobs/23')
    const panel = await screen.findByRole('region', { name: 'Resource usage' })
    expect(await within(panel).findByTestId('usage-empty')).toHaveTextContent('Not available')
    const usage = await screen.findByTestId('run-usage')
    expect(within(usage).getAllByText('Not available')).toHaveLength(4)
  })

  it('saves resource alert thresholds and checks their range', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const card = await screen.findByRole('region', { name: 'Alerting' })
    const memory = within(card).getByRole('spinbutton', { name: /Peak memory/ })
    const cpu = within(card).getByRole('spinbutton', { name: /CPU time/ })
    await user.type(memory, '0')
    await user.click(within(card).getAllByRole('button', { name: 'Save' }).at(-1)!)
    expect(await within(card).findByText(/Between 1 and 1048576/)).toBeInTheDocument()
    await user.clear(memory)
    await user.type(memory, '512')
    await user.type(cpu, '90')
    await user.click(within(card).getAllByRole('button', { name: 'Save' }).at(-1)!)
    await waitFor(() => expect(db.job(10)?.max_memory_mb).toBe(512))
    expect(db.job(10)?.max_cpu_seconds).toBe(90)
  })

  it('is hidden from the alerting settings of viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/10')
    await screen.findByRole('region', { name: 'Resource usage' })
    expect(screen.queryByRole('spinbutton', { name: /Peak memory/ })).not.toBeInTheDocument()
  })

  it('validates thresholds and sums CPU time in the mock like the server', () => {
    expect(usageLimitError({ max_memory_mb: 0 })).toMatch(/max_memory_mb/)
    expect(usageLimitError({ max_memory_mb: 1_048_577 })).toMatch(/max_memory_mb/)
    expect(usageLimitError({ max_cpu_seconds: 1.5 })).toMatch(/max_cpu_seconds/)
    expect(usageLimitError({ max_memory_mb: null, max_cpu_seconds: 2_592_000 })).toBeNull()
    const trend = buildTrend(db.runsOf(10), 90, new Date())
    const point = trend.points.find((p) => p.cpu_ms != null)!
    const run = db.runsOf(10).find((r) => r.id === point.run_id)!
    expect(point.cpu_ms).toBe(run.cpu_user_ms! + run.cpu_system_ms!)
  })
})
