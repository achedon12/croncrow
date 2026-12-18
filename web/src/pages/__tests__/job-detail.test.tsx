import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'

describe('job detail', () => {
  it('shows the command, schedule, next runs and the latest output with colours', async () => {
    renderApp('/jobs/2')
    expect(await screen.findByRole('heading', { level: 1, name: 'sitemap-generate.sh' })).toBeInTheDocument()
    expect(screen.getByText('/usr/local/bin/sitemap-generate.sh --push')).toBeInTheDocument()
    expect(screen.getByText('/etc/cron.d/shop:6')).toBeInTheDocument()
    expect(screen.getByText('Every day at 02:30')).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Schedule' })).getAllByRole('listitem')).toHaveLength(5)

    const output = await screen.findByRole('region', { name: 'Run output' })
    const error = within(output).getByText(/403 Forbidden/)
    expect(error).toHaveClass('ansi-red-fg')
  })

  it('searches the output and moves between matches', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/2')
    const output = await screen.findByRole('region', { name: 'Run output' })
    await user.type(screen.getByLabelText('Search output'), 'sitemap')
    expect(screen.getByText('1 of 4')).toBeInTheDocument()
    expect(output.querySelectorAll('mark')).toHaveLength(4)
    await user.keyboard('{Enter}')
    expect(screen.getByText('2 of 4')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Previous match' }))
    await user.click(screen.getByRole('button', { name: 'Previous match' }))
    expect(screen.getByText('4 of 4')).toBeInTheDocument()
    await user.clear(screen.getByLabelText('Search output'))
    await user.type(screen.getByLabelText('Search output'), 'nothing like this')
    expect(screen.getByText('No match')).toBeInTheDocument()
  })

  it('selects another run from the history and keeps it in the URL', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs/2')
    const history = await screen.findByRole('region', { name: 'Run history' })
    const success = (await within(history).findAllByRole('button', { name: /Succeeded/ }))[0]!
    await user.click(success)
    expect(router.state.location.search).toMatch(/^\?run=\d+$/)
    expect(await within(screen.getByRole('region', { name: 'Run output' })).findByText(/Sitemaps submitted/)).toBeInTheDocument()
    expect(success).toHaveAttribute('aria-current', 'true')
  })

  it('shows the truncation notice', async () => {
    const run = db.runsOf(1)[2]!
    renderApp(`/jobs/1?run=${run.id}`)
    expect(await screen.findByText(/only the first 256\sKB are shown/)).toBeInTheDocument()
  })

  it('explains a cron-log run and a missed run', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/11')
    expect(await screen.findByText('This run never started, so there is no output.')).toBeInTheDocument()
    const history = screen.getByRole('region', { name: 'Run history' })
    await user.click(within(history).getAllByRole('button', { name: /Started/ })[0]!)
    expect(await screen.findByText(/Only the start of this run is known/)).toBeInTheDocument()
  })

  it('enables full tracking after confirmation and shows it pending', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/11')
    const tracking = await screen.findByRole('region', { name: 'Full tracking' })
    await user.click(within(tracking).getByRole('button', { name: 'Enable Full Tracking' }))
    const dialog = await screen.findByRole('dialog', { name: 'Enable full tracking?' })
    expect(dialog).toHaveTextContent('croncrow-agent run --job')
    expect(dialog).toHaveTextContent('restores the original line')
    await user.click(within(dialog).getByRole('button', { name: 'Enable Full Tracking' }))
    expect(await within(tracking).findByText('Waiting for the agent')).toBeInTheDocument()
    expect(within(tracking).getByRole('button', { name: 'Enable Full Tracking' })).toBeDisabled()
    expect(db.state.jobPatches[11]?.pending?.enabled).toBe(true)
  })

  it('shows the server refusal for full tracking', async () => {
    server.use(http.post('/api/jobs/:id/full-tracking', () => HttpResponse.json({ error: 'the host disallows crontab edits' }, { status: 409 })))
    const user = userEvent.setup()
    renderApp('/jobs/11')
    const tracking = await screen.findByRole('region', { name: 'Full tracking' })
    await user.click(within(tracking).getByRole('button', { name: 'Enable Full Tracking' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Enable Full Tracking' }))
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('the host disallows crontab edits')
  })

  it('explains why a timer or a locked host cannot be tracked', async () => {
    renderApp('/jobs/13')
    expect(await screen.findByText(/systemd already records the output/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Enable Full Tracking' })).not.toBeInTheDocument()
  })

  it('saves the grace period and mutes alerts', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const alerting = await screen.findByRole('region', { name: 'Alerting' })
    expect(within(alerting).getByText('Server default')).toBeInTheDocument()
    const grace = within(alerting).getByLabelText(/Grace period/)
    await user.clear(grace)
    await user.type(grace, '5000')
    await user.click(within(alerting).getByRole('button', { name: 'Save' }))
    expect(within(alerting).getByText('Between 1 and 1440.')).toBeInTheDocument()
    await user.clear(grace)
    await user.type(grace, '20')
    await user.click(within(alerting).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.grace_minutes).toBe(20))
    // The card starts over with the saved values.
    const card = () => screen.getByRole('region', { name: 'Alerting' })
    expect(await screen.findByRole('button', { name: 'Use Default' })).toBeInTheDocument()

    await user.click(within(card()).getByRole('switch', { name: 'Mute alerts for this job' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.muted).toBe(true))
    await waitFor(() => expect(within(card()).getByRole('switch', { name: 'Mute alerts for this job' })).toBeChecked())

    await user.click(within(card()).getByRole('button', { name: 'Use Default' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.grace_minutes).toBeNull())
  })

  it('says when the job does not exist', async () => {
    renderApp('/jobs/9999')
    expect(await screen.findByText(/This job doesn’t exist any more/)).toBeInTheDocument()
  })
})
