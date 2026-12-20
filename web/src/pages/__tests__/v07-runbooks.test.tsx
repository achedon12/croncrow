import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { jobHasRunbook } from '../../mocks/v07runbooks'

// Incident ids follow the demo alerts' order, which depends on the time
// of day: find them by their job.
const incidentOf = (job: number) => db.incidents().find((i) => i.job_id === job)!
const runbookOf = (job: number) => db.state.runbooks?.find((rb) => rb.job_id === job)
const tagRunbook = (tag: string) => db.state.runbooks?.find((rb) => rb.tag === tag)

describe('runbooks', () => {
  it('shows the job runbook rendered, with the runbooks of its tags', async () => {
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    expect(await within(panel).findByRole('heading', { name: 'pg-backup.sh failed' })).toBeInTheDocument()
    expect(within(panel).getByRole('table')).toBeInTheDocument()
    expect(within(panel).getByText(/^Version 3, saved by oncall@example\.com/)).toBeInTheDocument()
    const dashboard = within(panel).getByRole('link', { name: 'https://grafana.example.com/d/postgres' })
    expect(dashboard).toHaveAttribute('target', '_blank')
    expect(dashboard).toHaveAttribute('rel', 'noopener noreferrer')
    const tag = within(panel).getByRole('region', { name: 'Runbook of the tag backups' })
    expect(within(tag).getByText(/Never delete the latest snapshot/)).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: 'Manage the runbooks of tags' })).toHaveAttribute('href', '/teams#tag-runbooks')
  })

  it('edits a runbook with a preview, and keeps raw HTML as text', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    await user.click(await within(panel).findByRole('button', { name: 'Edit runbook' }))
    const field = within(panel).getByLabelText('Runbook (Markdown)')
    await user.clear(field)
    await user.type(field, '## Steps{enter}{enter}1. Check **disk**{enter}2. <script>alert(1)</script> [x](javascript:alert(1))')
    expect(within(panel).getByText(/of 64 KB/)).toBeInTheDocument()

    await user.click(within(panel).getByRole('radio', { name: 'Preview' }))
    const preview = within(panel).getByRole('region', { name: 'Preview' })
    expect(within(preview).getByRole('heading', { name: 'Steps' })).toBeInTheDocument()
    expect(within(preview).getByText('disk').tagName).toBe('STRONG')
    expect(within(preview).getByText(/<script>alert\(1\)<\/script>/)).toBeInTheDocument()
    expect(preview.querySelector('script')).toBeNull()
    expect(within(preview).queryByRole('link')).not.toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Save runbook' }))
    await waitFor(() => expect(runbookOf(10)?.version).toBe(4))
    expect(runbookOf(10)?.body).toMatch(/^## Steps\n\n1\. Check \*\*disk\*\*/)
    expect(await screen.findByText('Runbook saved.')).toBeInTheDocument()
    expect(await within(panel).findByRole('heading', { name: 'Steps' })).toBeInTheDocument()
  })

  it('lists the versions, shows one and restores it as a new version', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    await user.click(await within(panel).findByRole('button', { name: 'History' }))
    const versions = await within(panel).findByRole('region', { name: 'Versions' })
    expect(await within(versions).findAllByRole('listitem')).toHaveLength(3)
    const latest = within(versions).getByRole('listitem', { name: 'Version 3' })
    expect(within(latest).getByText('Current')).toBeInTheDocument()
    expect(within(latest).queryByRole('button', { name: 'Restore version 3' })).not.toBeInTheDocument()

    await user.click(within(versions).getByRole('button', { name: 'View version 2' }))
    const dialog = await screen.findByRole('dialog', { name: 'Version 2' })
    expect(within(dialog).getByText(/Page the DBA on call if it fails twice/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Restore' }))
    await waitFor(() => expect(runbookOf(10)?.version).toBe(4))
    expect(runbookOf(10)?.body).toMatch(/Page the DBA on call if it fails twice in a row\.$/)
    expect(await screen.findByText('Version 2 restored, as a new version.')).toBeInTheDocument()
  })

  it('writes the first runbook of a job, then deletes it', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/11')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    expect(await within(panel).findByText('No runbook yet')).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Write a runbook' }))
    expect(within(panel).queryByRole('button', { name: 'Delete runbook' })).not.toBeInTheDocument()
    await user.type(within(panel).getByLabelText('Runbook (Markdown)'), 'Run `vacuumdb --all` again.')
    await user.click(within(panel).getByRole('button', { name: 'Save runbook' }))
    await waitFor(() => expect(runbookOf(11)?.body).toBe('Run `vacuumdb --all` again.'))
    expect((await within(panel).findByText('vacuumdb --all')).tagName).toBe('CODE')

    await user.click(within(panel).getByRole('button', { name: 'Edit runbook' }))
    await user.click(within(panel).getByRole('button', { name: 'Delete runbook' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete this runbook?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete runbook' }))
    await waitFor(() => expect(runbookOf(11)?.body).toBe(''))
    expect(await within(panel).findByText('No runbook yet')).toBeInTheDocument()
  })

  it('shows a member of the team read-only', async () => {
    const user = userEvent.setup()
    db.state.role = 'viewer'
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    expect(await within(panel).findByRole('heading', { name: 'pg-backup.sh failed' })).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Edit runbook' })).not.toBeInTheDocument()
    expect(within(panel).queryByRole('link', { name: 'Manage the runbooks of tags' })).not.toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'History' }))
    const versions = await within(panel).findByRole('region', { name: 'Versions' })
    expect(await within(versions).findByRole('button', { name: 'View version 1' })).toBeInTheDocument()
    expect(within(versions).queryByRole('button', { name: /^Restore/ })).not.toBeInTheDocument()
  })

  it('tells a member when a job has none', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/11')
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    expect(await within(panel).findByText('Nobody has written one for this job yet.')).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: 'Write a runbook' })).not.toBeInTheDocument()
  })

  it('links alerts to the runbook of their job', async () => {
    renderApp('/alerts')
    const links = await screen.findAllByRole('link', { name: 'Runbook' })
    expect(links.length).toBeGreaterThan(0)
    for (const link of links) expect(link.getAttribute('href')).toMatch(/^\/jobs\/\d+#runbook$/)
  })

  it('shows the runbook on the incident, collapsible', async () => {
    const user = userEvent.setup()
    renderApp(`/incidents/${incidentOf(13).id}`)
    const panel = await screen.findByRole('region', { name: 'Runbook' })
    expect(await within(panel).findByRole('region', { name: 'Runbook of the tag backups' })).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: 'Open with the job' })).toHaveAttribute('href', '/jobs/13#runbook')
    await user.click(within(panel).getByRole('button', { name: 'Hide' }))
    expect(within(panel).queryByRole('region', { name: 'Runbook of the tag backups' })).not.toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Show' }))
    expect(within(panel).getByRole('region', { name: 'Runbook of the tag backups' })).toBeInTheDocument()
  })

  it('leaves the incident without a runbook alone', async () => {
    renderApp(`/incidents/${db.incidents().find((i) => !jobHasRunbook(db, i.job_id))!.id}`)
    expect(await screen.findByRole('region', { name: 'Timeline' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Runbook' })).not.toBeInTheDocument()
  })

  it('lets a server admin manage the runbooks of tags', async () => {
    const user = userEvent.setup()
    renderApp('/teams')
    const panel = await screen.findByRole('region', { name: 'Tag runbooks' })
    const row = await within(panel).findByRole('listitem', { name: 'Runbook of the tag backups' })
    await user.click(within(row).getByRole('button', { name: 'View the runbook of backups' }))
    expect(within(row).getByText(/Never delete the latest snapshot/)).toBeInTheDocument()

    await user.click(within(row).getByRole('button', { name: 'Edit the runbook of backups' }))
    const field = within(row).getByLabelText('Runbook of the tag backups (Markdown)')
    await user.type(field, '{enter}- Check the repository with `restic check`.')
    await user.click(within(row).getByRole('button', { name: 'Save runbook' }))
    await waitFor(() => expect(tagRunbook('backups')?.version).toBe(3))

    await user.type(within(panel).getByLabelText('Tag'), 'Bad tag!')
    await user.click(within(panel).getByRole('button', { name: 'Write its runbook' }))
    expect(within(panel).getByText(/lowercase letters/)).toBeInTheDocument()
    await user.clear(within(panel).getByLabelText('Tag'))
    await user.type(within(panel).getByLabelText('Tag'), 'offsite')
    await user.click(within(panel).getByRole('button', { name: 'Write its runbook' }))
    await user.type(within(panel).getByLabelText('Runbook of the tag offsite (Markdown)'), 'Check the VPN to vault first.')
    await user.click(within(panel).getByRole('button', { name: 'Save runbook' }))
    await waitFor(() => expect(tagRunbook('offsite')?.body).toBe('Check the VPN to vault first.'))
    expect(await within(panel).findByRole('listitem', { name: 'Runbook of the tag offsite' })).toBeInTheDocument()
  })

  it('shows a member the runbooks of their tags, read-only', async () => {
    const user = userEvent.setup()
    db.state.role = 'viewer'
    renderApp('/teams')
    const panel = await screen.findByRole('region', { name: 'Tag runbooks' })
    const row = await within(panel).findByRole('listitem', { name: 'Runbook of the tag backups' })
    expect(within(row).queryByRole('button', { name: 'Edit the runbook of backups' })).not.toBeInTheDocument()
    expect(within(panel).queryByLabelText('Tag')).not.toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'History of the runbook of backups' }))
    expect(await within(row).findByRole('button', { name: 'View version 1' })).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: /^Restore/ })).not.toBeInTheDocument()
  })
})
