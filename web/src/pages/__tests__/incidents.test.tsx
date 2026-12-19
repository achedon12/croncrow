import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

const sitemapIncident = () => db.incidents().find((i) => i.job_id === 2)!

describe('incidents', () => {
  it('lists the active incidents and filters them', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/incidents')
    const list = await screen.findByRole('list', { name: 'Incidents' })
    expect(within(list).getByRole('link', { name: 'sitemap-generate.sh on web-1' })).toBeInTheDocument()
    expect(within(list).getByRole('link', { name: 'pg-dump-s3.timer on db-1' })).toBeInTheDocument()
    expect(within(list).queryByRole('link', { name: 'purge-cache.sh on web-1' })).not.toBeInTheDocument()
    expect(within(list).getAllByText('Acknowledged').length).toBeGreaterThan(0)

    await user.click(screen.getByRole('radio', { name: 'Resolved' }))
    expect(router.state.location.search).toBe('?status=resolved')
    expect(await screen.findByRole('link', { name: 'purge-cache.sh on web-1' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'sitemap-generate.sh on web-1' })).not.toBeInTheDocument()

    await user.click(screen.getByRole('radio', { name: 'All' }))
    await user.type(screen.getByRole('searchbox', { name: 'Search incidents' }), 'vacuum')
    await waitFor(() => expect(router.state.location.search).toBe('?status=all&q=vacuum'))
    expect(await screen.findByRole('link', { name: 'vacuumdb on db-1' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('link', { name: 'sitemap-generate.sh on web-1' })).not.toBeInTheDocument())
  })

  it('acknowledges, adds a note and resolves an incident', async () => {
    const user = userEvent.setup()
    const incident = sitemapIncident()
    renderApp(`/incidents/${incident.id}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'sitemap-generate.sh on web-1' })).toBeInTheDocument()
    const timeline = screen.getByRole('region', { name: 'Timeline' })
    expect(within(timeline).getByText('Escalated')).toBeInTheDocument()
    expect(within(timeline).getByText('Incident opened')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Acknowledge' }))
    await waitFor(() => expect(db.incident(incident.id)?.status).toBe('acknowledged'))
    expect(await within(timeline).findByText('admin@example.com', { exact: false })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Acknowledge' })).not.toBeInTheDocument()

    await user.type(within(timeline).getByLabelText('Add a note'), 'Upstream API key expired, renewed it.')
    await user.click(within(timeline).getByRole('button', { name: 'Add note' }))
    expect(await within(timeline).findByText('Upstream API key expired, renewed it.')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Resolve' }))
    const dialog = await screen.findByRole('dialog', { name: 'Resolve this incident?' })
    await user.type(within(dialog).getByLabelText(/Note/), 'Fixed for good.')
    await user.click(within(dialog).getByRole('button', { name: 'Resolve' }))
    await waitFor(() => expect(db.incident(incident.id)?.status).toBe('resolved'))
    expect(db.incident(incident.id)?.events?.at(-1)).toMatchObject({ kind: 'resolved', text: 'Fixed for good.' })
    expect(await screen.findByText('Fixed for good.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Resolve' })).not.toBeInTheDocument()
  })

  it('offers no action to viewers', async () => {
    db.state.role = 'viewer'
    renderApp(`/incidents/${sitemapIncident().id}`)
    expect(await screen.findByRole('heading', { level: 1, name: 'sitemap-generate.sh on web-1' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Acknowledge' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Resolve' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Add a note')).not.toBeInTheDocument()
  })

  it('links the job, the overview and the alerts to the incidents', async () => {
    const incident = sitemapIncident()
    const { unmount } = renderApp('/jobs/2')
    const link = await screen.findByRole('link', { name: 'View the incident' })
    expect(link).toHaveAttribute('href', `/incidents/${incident.id}`)
    expect(screen.getByText(`This job has an open incident (#${incident.id}): nobody acknowledged it yet.`)).toBeInTheDocument()
    unmount()

    const overview = renderApp('/')
    const open = db.incidents().filter((i) => i.status === 'open').length
    const acknowledged = db.incidents().filter((i) => i.status === 'acknowledged').length
    expect(open).toBeGreaterThan(1)
    expect(acknowledged).toBe(1)
    const summary = await screen.findByRole('link', { name: new RegExp(`^${open} open incidents, 1 acknowledged`) })
    expect(summary).toHaveAttribute('href', '/incidents')
    overview.unmount()

    renderApp('/alerts')
    const alertLinks = await screen.findAllByRole('link', { name: `Incident #${incident.id}` })
    expect(alertLinks[0]).toHaveAttribute('href', `/incidents/${incident.id}`)
  })
})
