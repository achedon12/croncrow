import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { anomaly, buildHeatmap, buildTrend } from '../../mocks/v05'
import type { Run } from '../../lib/types'

const run = (id: number, hoursAgo: number, duration: number, output: number, status: Run['status'] = 'success'): Run =>
  ({
    id,
    status,
    started_at: new Date(Date.UTC(2026, 11, 10, 12) - hoursAgo * 3_600_000).toISOString(),
    duration_ms: duration,
    output_size: output,
  }) as Run

describe('trends', () => {
  it('flags only clear departures from the job’s own history', () => {
    const base = Array.from({ length: 10 }, () => 60_000)
    expect(anomaly(base, 600_000, 1000)).toBe('high')
    expect(anomaly(base, 3_000, 1000)).toBe('low')
    expect(anomaly(base, 64_000, 1000)).toBe('')
    expect(anomaly(base.slice(0, 5), 600_000, 1000)).toBe('')
    expect(anomaly(Array(10).fill(200), 900, 1000)).toBe('')

    const runs = [...Array.from({ length: 12 }, (_, i) => run(i + 1, 40 - i, 60_000, 2048)), run(13, 2, 600_000, 2048), run(14, 1, 60_000, 900_000, 'failed')]
    const trend = buildTrend(runs, 7, new Date(Date.UTC(2026, 11, 10, 12)))
    expect(trend.anomalies).toBe(2)
    expect(trend.points.at(-2)?.duration_anomaly).toBe('high')
    expect(trend.points.at(-1)?.output_anomaly).toBe('high')

    const map = buildHeatmap([run(1, 0, 1, 1, 'failed'), run(2, 0, 1, 1), run(3, 24 * 30, 1, 1, 'failed')], 7, new Date(Date.UTC(2026, 11, 10, 13)))
    // 2026-12-10 is a Thursday: index 3, Monday first.
    expect(map.runs[3]![12]).toBe(2)
    expect(map.failed[3]![12]).toBe(1)
    expect(map.failed.flat().reduce((a, b) => a + b)).toBe(1)
  })

  it('shows the trend charts on a job and the failure heatmap on its host', async () => {
    const user = userEvent.setup()
    const { unmount } = renderApp('/jobs/2')
    const panel = await screen.findByRole('region', { name: 'Trends' })
    expect(await within(panel).findByText('Duration')).toBeInTheDocument()
    expect(within(panel).getByText('Output size')).toBeInTheDocument()
    await user.click(within(panel).getByRole('radio', { name: '7 days' }))
    expect(within(panel).getByRole('radio', { name: '7 days' })).toBeChecked()
    unmount()

    renderApp('/hosts/1')
    const map = await screen.findByRole('region', { name: 'Failures by day and hour' })
    const table = await within(map).findByRole('table')
    expect(within(table).getAllByRole('row')).toHaveLength(8)
    expect(within(table).getAllByRole('rowheader')[0]).toHaveTextContent('Mon')
  })
})
