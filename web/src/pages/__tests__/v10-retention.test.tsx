import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import type { RetentionPreview } from '../../lib/types'

const DAY = 86_400_000

/** A call of the API, as the interface makes it. */
const send = (method: string, path: string, body?: unknown) =>
  fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

const previewOf = async (path: string, body: unknown = {}) => (await (await send('POST', path, body)).json()) as RetentionPreview

describe('retention policies per team or tag', () => {
  it('lists a team rule, previews and saves a team rule with an output limit, and edits a tag rule', async () => {
    const user = userEvent.setup()
    renderApp('/storage')
    const rules = await screen.findByRole('region', { name: 'Retention rules' })
    const data = within(rules).getByText('Data').closest('li')!
    expect(data).toHaveTextContent('kept 21 days')
    expect(data).toHaveTextContent(/output cut at 64\sKB/)

    await user.click(within(rules).getByRole('radio', { name: 'Team' }))
    await user.selectOptions(within(rules).getByRole('combobox', { name: 'Team' }), '1')
    const days = within(rules).getByLabelText('days')
    await user.clear(days)
    await user.type(days, '1')
    await user.selectOptions(within(rules).getByRole('combobox', { name: 'Output kept per run' }), '4096')
    await user.click(within(rules).getByRole('button', { name: 'Preview' }))
    const box = await within(rules).findByRole('status', { name: 'At the next cleanup' })
    const expected = await previewOf('/api/retention-rules/preview', { scope: 'team', team_id: 1, days: 1, max_output_bytes: 4096 })
    expect(expected.runs).toBeGreaterThan(0)
    expect(box).toHaveTextContent(new RegExp(`${expected.runs} runs? deleted`))
    expect(within(box).getByRole('table', { name: 'By team' })).toHaveTextContent('Default')
    // Nothing is saved by a preview.
    expect(db.state.retentionRules.some((r) => r.scope === 'team' && r.team_id === 1)).toBe(false)

    await user.click(within(rules).getByRole('button', { name: 'Save Rule' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.scope === 'team' && r.team_id === 1)).toMatchObject({ days: 1, max_output_bytes: 4096 }))
    expect(db.state.audit[0]).toMatchObject({ action: 'retention_rule.save', target_type: 'team', target: 'Default' })

    // Editing the tag rule keeps its days and adds an output limit.
    await user.click(within(rules).getByRole('button', { name: 'Edit the rule of backups' }))
    const form = within(rules).getByRole('form', { name: 'Rule of backups' })
    expect(within(form).getByLabelText('days')).toHaveValue(365)
    await user.selectOptions(within(form).getByRole('combobox', { name: 'Output kept per run' }), '16384')
    await user.click(within(form).getByRole('button', { name: 'Save Rule' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.tag === 'backups')).toMatchObject({ days: 365, max_output_bytes: 16384 }))
  })

  it('refuses a rule with neither days nor an output limit', async () => {
    const user = userEvent.setup()
    renderApp('/storage')
    const rules = await screen.findByRole('region', { name: 'Retention rules' })
    await user.type(within(rules).getByLabelText('Tag'), 'web')
    await user.clear(within(rules).getByLabelText('days'))
    await user.click(within(rules).getByRole('button', { name: 'Save Rule' }))
    expect(await within(rules).findByText('Give a number of days, an output limit, or both.')).toBeInTheDocument()
    expect(db.state.retentionRules.some((r) => r.tag === 'web')).toBe(false)
    expect((await send('POST', '/api/retention-rules', { scope: 'tag', tag: 'web', max_output_bytes: 100 })).status).toBe(400)
    // An output limit alone is enough.
    expect((await send('POST', '/api/retention-rules', { scope: 'tag', tag: 'web', max_output_bytes: 2048 })).status).toBe(201)
  })

  it('lets a team admin set the rule of the team in the Teams page, after a preview, and delete it', async () => {
    const user = userEvent.setup()
    renderApp('/teams')
    await user.click(await screen.findByRole('button', { name: /^Data/ }))
    const panel = await screen.findByRole('region', { name: 'Retention' })
    expect(await within(panel).findByText('The rule of Data:')).toBeInTheDocument()
    const days = within(panel).getByLabelText('days')
    expect(days).toHaveValue(21)
    await user.clear(days)
    await user.type(days, '1')
    await user.click(within(panel).getByRole('button', { name: 'Preview' }))
    const box = await within(panel).findByRole('status', { name: 'At the next cleanup' })
    const expected = await previewOf('/api/teams/2/retention/preview', { days: 1 })
    expect(box).toHaveTextContent(expected.runs || expected.trimmed_runs ? `${expected.runs} run` : 'Nothing to remove')
    await user.click(within(panel).getByRole('button', { name: 'Save Rule' }))
    await waitFor(() => expect(db.state.retentionRules.find((r) => r.team_id === 2)).toMatchObject({ days: 1, max_output_bytes: 65_536 }))
    expect(await screen.findByText('Retention rule of Data saved.')).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Delete the Rule' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete the retention rule of Data?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.retentionRules.some((r) => r.team_id === 2)).toBe(false))
    expect(await within(panel).findByText(/No team rule/)).toBeInTheDocument()
    expect(db.state.audit[0]).toMatchObject({ action: 'retention_rule.delete', target_type: 'team', target: 'Data' })
  })

  it('shows the rule to a viewer without a way to change it, and the server refuses', async () => {
    db.state.role = 'viewer'
    renderApp('/teams')
    const panel = await screen.findByRole('region', { name: 'Retention' })
    expect(await within(panel).findByText('No team rule: runs follow the global retention (30 days).')).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Save Rule' })).not.toBeInTheDocument()
    expect((await send('PUT', '/api/teams/1/retention', { days: 3 })).status).toBe(403)
    expect((await send('POST', '/api/teams/1/retention/preview', {})).status).toBe(403)
    // Another team's rule is not found, as if it did not exist.
    expect((await send('GET', '/api/teams/2/retention')).status).toBe(404)
    expect((await send('POST', '/api/retention-rules/preview', {})).status).toBe(403)
  })

  it('follows the team a job is in now', async () => {
    expect((await send('PUT', '/api/teams/1/retention', { days: 1 })).status).toBe(201)
    const now = db.now().getTime()
    const job = db
      .jobs()
      .find((j) => j.team_id === 1 && j.id !== 1 && !(j.effective_tags ?? []).includes('backups') && db.runsOf(j.id).some((r) => Date.parse(r.started_at) < now - DAY))!
    const old = db.runsOf(job.id).filter((r) => Date.parse(r.started_at) < now - DAY).length
    const before = await previewOf('/api/teams/1/retention/preview')
    db.state.jobPatches[job.id] = { ...db.state.jobPatches[job.id], team_id: 2 }
    const after = await previewOf('/api/teams/1/retention/preview')
    expect(before.runs - after.runs).toBe(old)
    expect(after.teams.map((t) => t.team_id)).toEqual([1])
  })
})
