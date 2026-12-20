import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { safeDeployUrl } from '../../lib/deploys'
import type { DeployMarker } from '../../lib/types'

/** A call of the API, as the interface makes it. */
const send = (method: string, path: string, body?: unknown) =>
  fetch(path, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
    body: body === undefined ? undefined : JSON.stringify(body),
  })

describe('deployment markers', () => {
  it('draws the deployments on a job’s trend charts and lists them', async () => {
    renderApp('/jobs/2')
    const trends = await screen.findByRole('region', { name: 'Trends' })
    const marks = await within(trends).findAllByTestId('deploy-mark')
    const sitemap = marks.find((m) => m.getAttribute('aria-label')?.startsWith('Deployment: sitemap-generate 3.1'))!
    expect(sitemap.tagName).toBe('A')
    expect(sitemap).toHaveAttribute('href', 'https://git.example.com/acme/shop/-/pipelines/4812')
    expect(sitemap).toHaveAttribute('target', '_blank')
    expect(sitemap).toHaveAttribute('rel', 'noopener noreferrer')
    // The release of the shop, on a tag the job carries, too.
    expect(marks.some((m) => m.getAttribute('aria-label')?.startsWith('Deployment: shop v4.12'))).toBe(true)
    expect(within(trends).getByText('Deployment')).toBeInTheDocument()

    const panel = await screen.findByRole('region', { name: 'Deployments' })
    const items = within(within(panel).getByTestId('deploy-list')).getAllByRole('listitem')
    expect(items.map((li) => li.querySelector('a, span')?.textContent)).toEqual(['sitemap-generate 3.1', 'shop v4.12'])
    expect(items[0]).toHaveTextContent('on the job · API token gitlab-ci')
    expect(items[1]).toHaveTextContent('on tag shop · API token github-actions')
    expect(within(panel).getByText('2 in the last 90 days')).toBeInTheDocument()
  })

  it('records a deployment by hand, then deletes it', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/3')
    const panel = await screen.findByRole('region', { name: 'Deployments' })
    const form = within(panel).getByRole('form', { name: 'Add a deployment' })
    expect(within(form).getByRole('button', { name: 'Add a deployment' })).toBeDisabled()
    await user.type(within(form).getByLabelText('Title'), 'purge-cache 1.2')
    await user.type(within(form).getByLabelText(/^Link/), 'https://ci.example.com/run/7')
    await user.type(within(form).getByLabelText(/^Description/), 'Purges by tag')
    await user.click(within(form).getByRole('button', { name: 'Add a deployment' }))
    expect(await screen.findByText('Deployment recorded')).toBeInTheDocument()
    const made = db.state.deploys!.find((d) => d.title === 'purge-cache 1.2')!
    expect(made).toMatchObject({ job_id: 3, team_id: 1, url: 'https://ci.example.com/run/7', description: 'Purges by tag' })
    expect(db.state.audit[0]).toMatchObject({ action: 'deploy.create', target: 'purge-cache 1.2' })
    expect(await within(panel).findByRole('link', { name: 'purge-cache 1.2' })).toHaveAttribute('href', 'https://ci.example.com/run/7')

    await user.click(within(panel).getByRole('button', { name: 'Delete purge-cache 1.2' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete this deployment?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('Deployment deleted')).toBeInTheDocument()
    await waitFor(() => expect(within(panel).queryByText('purge-cache 1.2')).not.toBeInTheDocument())
    expect(db.state.deploys!.some((d) => d.title === 'purge-cache 1.2')).toBe(false)
    expect(db.state.audit[0]).toMatchObject({ action: 'deploy.delete' })
  })

  it('shows them to viewers without letting them change anything', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/2')
    const panel = await screen.findByRole('region', { name: 'Deployments' })
    expect(within(panel).getByText('sitemap-generate 3.1')).toBeInTheDocument()
    expect(within(panel).queryByRole('form')).not.toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: /^Delete / })).not.toBeInTheDocument()
    expect((await send('POST', '/api/deploys', { job_id: 2, title: 'x' })).status).toBe(403)
    expect((await send('DELETE', '/api/deploys/1')).status).toBe(403)
  })

  it('puts the deployments before an incident in its timeline', async () => {
    const incident = db.incidents().find((i) => i.job_id === 2 && i.status === 'open')!
    renderApp(`/incidents/${incident.id}`)
    const timeline = await screen.findByRole('region', { name: 'Timeline' })
    const rows = await within(timeline).findAllByTestId('incident-deploy')
    expect(rows[0]).toHaveTextContent('Deployed: sitemap-generate 3.1')
    expect(rows[0]).toHaveTextContent('Pushes the sitemap to the new search console API.')
    expect(within(rows[0]!).getByRole('link', { name: 'Open the deployment' })).toHaveAttribute('rel', 'noopener noreferrer')
    // Older than a day before the incident opened: left out.
    expect(within(timeline).queryByText(/shop v4\.12/)).not.toBeInTheDocument()
  })

  it('draws the host’s deployments and its jobs’ on its health charts', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/2')
    const panel = await screen.findByRole('region', { name: 'Health' })
    const charts = await within(panel).findByTestId('health-charts')
    expect(within(charts).queryAllByTestId('deploy-mark')).toHaveLength(0)
    await user.click(within(panel).getByRole('radio', { name: '7 days' }))
    await waitFor(() => expect(within(within(panel).getByTestId('health-charts')).getAllByTestId('deploy-mark').length).toBeGreaterThan(0))
    const labels = within(within(panel).getByTestId('health-charts'))
      .getAllByTestId('deploy-mark')
      .map((m) => m.getAttribute('aria-label') ?? '')
    expect(labels.some((l) => l.startsWith('Deployment: PostgreSQL 17.2'))).toBe(true)
    expect(labels.some((l) => l.startsWith('Deployment: pg-dump-s3 2.0'))).toBe(true)
  })

  it('refuses what the server refuses', async () => {
    const bad = [
      { job_id: 2, title: 'x', url: 'javascript:alert(1)' },
      { job_id: 2, title: 'x', url: 'data:text/html,hi' },
      { job_id: 2, title: 'x', url: 'https://user:pw@example.com/' },
      { job_id: 2, title: 'x'.repeat(201) },
      { job_id: 2, title: 'x', description: 'x'.repeat(1001) },
      { job_id: 2, title: 'x', at: new Date(Date.now() - 8 * 86_400_000).toISOString() },
      { title: 'x' },
      { job_id: 2, host_id: 1, title: 'x' },
      { job_id: 2, team_id: 1, title: 'x' },
      { tag: 'shop', title: 'x' },
    ]
    for (const body of bad) expect((await send('POST', '/api/deploys', body)).status, JSON.stringify(body)).toBe(400)
    expect((await send('POST', '/api/deploys', { job_id: 9999, title: 'x' })).status).toBe(404)
    const made = await send('POST', '/api/deploys', { tag: 'shop', team_id: 1, title: 'shop v4.13' })
    expect(made.status).toBe(201)
    const marker = (await made.json()) as DeployMarker
    expect(marker).toMatchObject({ tag: 'shop', team_id: 1, job_id: null, host_id: null })
    const list = (await (await send('GET', '/api/deploys?tag=shop')).json()) as DeployMarker[]
    expect(list.map((d) => d.title)).toEqual(['shop v4.13', 'shop v4.12'])
    expect((await send('GET', '/api/deploys?limit=0')).status).toBe(400)
    expect((await send('GET', '/api/deploys?job=9999')).status).toBe(404)
  })

  it('only follows http and https links', () => {
    expect(safeDeployUrl('https://ci.example.com/1')).toBe('https://ci.example.com/1')
    expect(safeDeployUrl('HTTP://ci.example.com/1')).toBe('HTTP://ci.example.com/1')
    expect(safeDeployUrl('javascript:alert(1)')).toBeNull()
    expect(safeDeployUrl(' https://x')).toBeNull()
    expect(safeDeployUrl('')).toBeNull()
  })

  it('offers the deploys:write scope for API tokens', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=tokens')
    await user.click(await screen.findByRole('button', { name: 'Create Token' }))
    const dialog = await screen.findByRole('dialog', { name: 'Create Token' })
    await user.type(within(dialog).getByLabelText('Name'), 'CI')
    await user.click(within(dialog).getByRole('checkbox', { name: 'Record deployments' }))
    await user.click(within(dialog).getByRole('button', { name: 'Create Token' }))
    await user.click(within(await screen.findByRole('dialog', { name: 'Token created' })).getByRole('button', { name: 'Done' }))
    expect(db.state.apiTokens.at(-1)).toMatchObject({ name: 'CI', scopes: ['read', 'deploys:write'] })
  })
})
