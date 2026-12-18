import { describe, expect, it } from 'vitest'
import { screen } from '@testing-library/react'
import { renderWithProviders } from '../../test/render'
import type { Run, RunStatus } from '../../lib/types'
import { RunStrip } from '../runs/RunStrip'

const run = (id: number, status: RunStatus): Run => ({
  id,
  job_id: 1,
  source: 'wrapper',
  started_at: new Date(Date.UTC(2026, 11, 18, 10, id)).toISOString(),
  ended_at: null,
  duration_ms: 1000,
  exit_code: status === 'failed' ? 1 : 0,
  status,
  output_size: 0,
  output_truncated: false,
})

describe('RunStrip', () => {
  it('says in words what the ticks show', () => {
    renderWithProviders(<RunStrip runs={[run(4, 'failed'), run(3, 'success'), run(2, 'missed'), run(1, 'success')]} count={10} />)
    expect(screen.getByRole('img')).toHaveAccessibleName('Last 4 runs: 2 succeeded, 1 failed, 1 missed')
  })

  it('speaks the selected language', () => {
    renderWithProviders(<RunStrip runs={[run(1, 'success')]} />, 'fr')
    expect(screen.getByRole('img').getAttribute('aria-label')).toMatch(/^Dernière exécution\u00a0: 1 /)
  })

  it('announces loading before the runs arrive', () => {
    renderWithProviders(<RunStrip runs={undefined} />)
    expect(screen.getByRole('img')).toHaveAccessibleName('Loading…')
  })
})
