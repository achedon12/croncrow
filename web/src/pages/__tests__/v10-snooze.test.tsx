import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('snooze links', () => {
  it('shows the silences snooze links made, with their channel and incident', async () => {
    const incident = db.incidents().find((i) => i.status !== 'resolved')!
    db.state.silences.push({
      id: 50,
      scope: 'job',
      host_id: incident.host_id,
      job_id: incident.job_id,
      reason: 'Snoozed for 1h from a notification',
      starts_at: new Date(db.now().getTime() - 10 * 60_000).toISOString(),
      ends_at: new Date(db.now().getTime() + 50 * 60_000).toISOString(),
      weekly: null,
      created_at: new Date(db.now().getTime() - 10 * 60_000).toISOString(),
      created_by: { kind: 'link', name: 'Ops Slack' },
      incident_id: incident.id,
    })
    renderApp('/silences')
    const lines = await screen.findAllByTestId('silence-snoozed-by')
    // The demo's own, ended, and this one.
    expect(lines).toHaveLength(2)
    const line = lines.find((l) => l.textContent?.includes('Ops Slack'))!
    expect(line).toHaveTextContent(`Snoozed from the notification sent to Ops Slack · Incident #${incident.id}`)
    expect(within(line).getByRole('link', { name: `Incident #${incident.id}` })).toHaveAttribute('href', `/incidents/${incident.id}`)
    expect(lines.some((l) => l.textContent === 'Snoozed from the notification sent to #ops-alerts')).toBe(true)
  })

  it('shows a snooze in the incident timeline, with the link that made it', async () => {
    const incident = db.incidents().find((i) => i.status !== 'resolved')!
    const until = new Date(db.now().getTime() + 4 * 3_600_000).toISOString()
    db.state.incidentPatches[incident.id] = {
      events: [{ id: 9001, at: db.now().toISOString(), kind: 'snoozed', run_id: null, actor: { kind: 'link', name: 'Ops Slack' }, text: `until ${until}` }],
    }
    renderApp(`/incidents/${incident.id}`)
    const label = await screen.findByText('Snoozed')
    const row = label.closest('li')!
    expect(row).toHaveTextContent('the link sent to Ops Slack')
    expect(row).toHaveTextContent(/Alerts of the job silenced until/)
    expect(row).not.toHaveTextContent(until)
  })
})
