import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { approvalsOf } from '../../mocks/v10approvals'
import { githubRepoSeed } from '../../mocks/github'
import { sshHostSeed } from '../../mocks/sshHosts'

/** A call of the API, as the interface makes it. */
const send = (method: string, path: string, body?: unknown) =>
  fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

describe('four-eyes approval', () => {
  it('lists the pending request of the Data team and approves it: the job runs once', async () => {
    const user = userEvent.setup()
    renderApp('/approvals')
    const pending = await screen.findByRole('region', { name: 'Waiting for approval' })
    const row = (await within(pending).findByText('Run warm-cache.sh on db-1 now')).closest('li')!
    expect(row).toHaveTextContent('Asked by dev-team@example.com')
    expect(row).toHaveTextContent('Data')
    await user.click(within(row).getByRole('button', { name: 'Approve' }))
    const dialog = await screen.findByRole('dialog', { name: 'Approve this request?' })
    await user.type(within(dialog).getByLabelText(/^Note/), 'cache is cold')
    await user.click(within(dialog).getByRole('button', { name: 'Approve' }))
    expect(await screen.findByText('Approved: the action ran.')).toBeInTheDocument()
    expect(db.runNowOf(15)?.state).toBe('pending')
    expect(approvalsOf(db)[0]).toMatchObject({ status: 'approved', decided_by_id: 1, note: 'cache is cold' })
    expect(db.state.audit[0]).toMatchObject({ action: 'approval.approve' })
    const recent = screen.getByRole('region', { name: 'Recent answers' })
    expect(await within(recent).findByText('Approved')).toBeInTheDocument()
    expect(await within(pending).findByText('Nothing waits for approval.')).toBeInTheDocument()
    // Answered once.
    expect((await send('POST', '/api/approvals/1/approve')).status).toBe(409)
  })

  it('holds a run of a job of a team that requires approval, shows it on the job, and lets its requester cancel it', async () => {
    const user = userEvent.setup()
    db.state.jobPatches[3] = { team_id: 2 }
    renderApp('/jobs/3')
    await user.click(await screen.findByRole('button', { name: 'Run Now' }))
    const dialog = await screen.findByRole('dialog', { name: 'Run purge-cache.sh now?' })
    expect(await within(dialog).findByText(/This team requires approval/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Run Now' }))
    expect(await screen.findByText(/Approval requested/)).toBeInTheDocument()
    expect(db.runNowOf(3)).toBeUndefined()
    const panel = await screen.findByRole('region', { name: 'Waiting for approval' })
    expect(within(panel).getByText(/Asked by you/)).toBeInTheDocument()
    // Its requester cannot approve it, only cancel it.
    expect(within(panel).queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
    expect((await send('POST', '/api/approvals/2/approve')).status).toBe(403)
    // The same request twice is refused.
    expect((await send('POST', '/api/jobs/3/run')).status).toBe(409)
    await user.click(within(panel).getByRole('button', { name: 'Cancel request' }))
    expect(await screen.findByText('Request cancelled.')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Waiting for approval' })).not.toBeInTheDocument())
    expect(approvalsOf(db).find((a) => a.id === 2)?.status).toBe('cancelled')
  })

  it('holds full tracking and host deletion the same way, and leaves the other teams as before', async () => {
    db.state.jobPatches[3] = { team_id: 2 }
    let answer = await send('POST', '/api/jobs/3/full-tracking', { enabled: false })
    expect(answer.status).toBe(202)
    expect(await answer.json()).toMatchObject({ state: 'approval_required', approval: { action: 'full_tracking', enabled: false, status: 'pending', mine: true } })
    answer = await send('DELETE', '/api/hosts/1')
    expect(answer.status).toBe(202)
    expect(db.host(1)).not.toBeNull()
    // The Default team keeps it off: the job runs right away.
    answer = await send('POST', '/api/jobs/10/run')
    expect(answer.status).toBe(202)
    expect(await answer.json()).toMatchObject({ state: 'pending' })
  })

  it('holds the deletion of a GitHub repository of a team that requires approval, and every other deleting route', async () => {
    const user = userEvent.setup()
    const repo = githubRepoSeed(db.now())[0]!
    db.state.githubRepos = [{ ...repo, team_id: 2 }]
    renderApp('/github')
    const row = (await screen.findByText('acme/backups')).closest('li')!
    await user.click(within(row).getByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove acme/backups?' })
    expect(within(dialog).getByText(/This team requires approval/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText(/Approval requested/)).toBeInTheDocument()
    expect(db.state.githubRepos).toHaveLength(1)
    expect(approvalsOf(db).at(-1)).toMatchObject({ action: 'delete_source', source_type: 'github_repo', source_id: repo.id, status: 'pending' })
    expect((await send('DELETE', `/api/github/repos/${repo.id}`)).status).toBe(409)
    // An SSH host, by either route, and a push check of the team.
    const ssh = sshHostSeed(db.now())[0]!
    db.state.sshHosts = [{ ...ssh, team_id: 2 }]
    expect((await send('DELETE', `/api/ssh-hosts/${ssh.id}`)).status).toBe(202)
    expect((await send('DELETE', `/api/hosts/${ssh.id}`)).status).toBe(409)
    expect(db.state.sshHosts).toHaveLength(1)
    const check = db.state.checks[0]!
    db.state.jobPatches[check.id] = { team_id: 2 }
    const answer = await send('DELETE', `/api/checks/${check.id}`)
    expect(answer.status).toBe(202)
    expect(await answer.json()).toMatchObject({ approval: { action: 'delete_job', job_id: check.id } })
    expect(db.state.checks.some((c) => c.id === check.id)).toBe(true)
  })

  it('refuses an expired request and lists it as expired', async () => {
    const request = approvalsOf(db)[0]!
    request.expires_at = new Date(db.now().getTime() - 1000).toISOString()
    expect((await send('POST', '/api/approvals/1/approve')).status).toBe(410)
    renderApp('/approvals')
    const recent = await screen.findByRole('region', { name: 'Recent answers' })
    expect(await within(recent).findByText('Expired')).toBeInTheDocument()
    expect(db.state.audit.some((e) => e.action === 'approval.expire')).toBe(true)
  })

  it('lets a team admin turn it on, in the Teams page', async () => {
    const user = userEvent.setup()
    renderApp('/teams')
    const panel = await screen.findByRole('region', { name: 'Four-eyes approval' })
    expect(within(panel).getByText('Off')).toBeInTheDocument()
    await user.click(within(panel).getByRole('switch', { name: 'Require a second person in Default' }))
    expect(await screen.findByText('Four-eyes approval is on for Default.')).toBeInTheDocument()
    expect(db.state.teams[0]).toMatchObject({ require_approval: true, approval_ttl_minutes: 60 })
    expect(db.state.audit[0]).toMatchObject({ action: 'team.approval' })
    await user.selectOptions(within(panel).getByLabelText(/^A request waits/), '30')
    await waitFor(() => expect(db.state.teams[0]).toMatchObject({ approval_ttl_minutes: 30 }))
  })

  it('shows the requests to a viewer without a way to answer them', async () => {
    db.state.role = 'viewer'
    db.state.teams[0]!.require_approval = true
    approvalsOf(db).push({ ...approvalsOf(db)[0]!, id: 9, team_id: 1, job_id: 10, target: 'pg-backup.sh on db-1', requested_by_id: 2 })
    renderApp('/approvals')
    const pending = await screen.findByRole('region', { name: 'Waiting for approval' })
    expect(await within(pending).findByText('Run pg-backup.sh on db-1 now')).toBeInTheDocument()
    // Not the Data team's, which a viewer of Default does not see.
    expect(within(pending).queryByText(/warm-cache/)).not.toBeInTheDocument()
    expect(within(pending).queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument()
    // A server administrator outside the team is not named.
    expect(within(pending).getByText(/Asked by someone outside the team/)).toBeInTheDocument()
  })
})
