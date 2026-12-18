import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'

describe('run now', () => {
  it('says what runs, where and as whom, then shows the pending request', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    await user.click(await screen.findByRole('button', { name: 'Run Now' }))
    const dialog = await screen.findByRole('dialog', { name: 'Run pg-backup.sh now?' })
    expect(within(dialog).getByText(/starts right away, outside its schedule/)).toBeInTheDocument()
    expect(within(dialog).getByText('/usr/local/bin/pg-backup.sh --all --compress=zstd')).toBeInTheDocument()
    expect(within(dialog).getByText('db-1')).toBeInTheDocument()
    expect(within(dialog).getByText('postgres')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Run Now' }))
    expect(await screen.findByText(/waiting for the agent to pick it up/)).toBeInTheDocument()
    expect(db.runNowOf(10)?.state).toBe('pending')
    expect(screen.getByRole('button', { name: 'Run Now' })).toBeDisabled()
  })

  it('explains a refusal and the rate limit', async () => {
    const user = userEvent.setup()
    server.use(http.post('/api/jobs/:id/run', () => HttpResponse.json({ error: 'the host is offline' }, { status: 409 })))
    renderApp('/jobs/10')
    await user.click(await screen.findByRole('button', { name: 'Run Now' }))
    let dialog = await screen.findByRole('dialog', { name: 'Run pg-backup.sh now?' })
    await user.click(within(dialog).getByRole('button', { name: 'Run Now' }))
    expect(await within(dialog).findByText('The job can’t be started now: the host is offline')).toBeInTheDocument()

    server.use(
      http.post('/api/jobs/:id/run', () => HttpResponse.json({ error: 'too many' }, { status: 429, headers: { 'Retry-After': '12' } })),
    )
    await user.click(within(dialog).getByRole('button', { name: 'Run Now' }))
    dialog = await screen.findByRole('dialog', { name: 'Run pg-backup.sh now?' })
    expect(await within(dialog).findByText('Too many run requests in a row. Try again in 12 s.')).toBeInTheDocument()
  })

  it('tells admins how to allow it when the agent does not', async () => {
    renderApp('/jobs/17')
    expect(await screen.findByRole('heading', { level: 1, name: 'restic backup' })).toBeInTheDocument()
    expect(await screen.findByText('allow_run_now: true')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Run Now' })).not.toBeInTheDocument()
  })

  it('is not offered to viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/10')
    expect(await screen.findByRole('heading', { level: 1, name: 'pg-backup.sh' })).toBeInTheDocument()
    await screen.findByRole('region', { name: 'Run history' })
    expect(screen.queryByRole('button', { name: 'Run Now' })).not.toBeInTheDocument()
    expect(screen.queryByText('allow_run_now: true')).not.toBeInTheDocument()
  })

  it('marks manual runs in the history', async () => {
    renderApp('/jobs/10')
    const history = await screen.findByRole('region', { name: 'Run history' })
    expect(await within(history).findByText('Manual')).toBeInTheDocument()
  })
})

describe('output assertions', () => {
  it('shows why an assertion failed a run', async () => {
    const run = db.runsOf(3)[20]!
    renderApp(`/jobs/3?runs_page=2&run=${run.id}`)
    const history = await screen.findByRole('region', { name: 'Run history' })
    expect(await within(history).findByText('Output did not match /entries removed/')).toBeInTheDocument()
    const output = screen.getByRole('region', { name: 'Output' })
    expect(await within(output).findByText('Output did not match /entries removed/')).toBeInTheDocument()
  })

  it('saves the patterns and shows the server’s error', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/1')
    const panel = await screen.findByRole('region', { name: 'Output assertions' })
    expect(within(panel).getAllByText(/0\/512 characters/)).toHaveLength(2)
    const failure = within(panel).getByLabelText(/Failure pattern/)
    expect(failure).toHaveAttribute('maxlength', '512')
    await user.type(failure, 'error (')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    expect(await within(panel).findByText(/The pattern was refused: output_failure_pattern: error parsing regexp/)).toBeInTheDocument()
    await user.clear(failure)
    await user.type(failure, 'SQLSTATE')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.jobPatches[1]?.output_failure_pattern).toBe('SQLSTATE'))
    expect(db.state.audit[0]).toMatchObject({ action: 'job.assertions', target_id: 1 })
  })

  it('warns when the runs have no output to check', async () => {
    renderApp('/jobs/17')
    const panel = await screen.findByRole('region', { name: 'Output assertions' })
    expect(within(panel).getByText(/no captured output/)).toBeInTheDocument()
  })
})
