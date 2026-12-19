import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { server } from '../../test/server'

describe('overview', () => {
  it('shows the health summary, failures, missed runs and offline hosts', async () => {
    renderApp('/')
    const health = await screen.findByRole('region', { name: '4 jobs failing, 2 missed runs, 1 host offline' })
    const failing = within(health).getByRole('link', { name: /^Failing/ })
    expect(failing).toHaveAttribute('href', '/jobs?status=failing')
    expect(failing).toHaveTextContent('4')
    expect(within(health).getByText('46 jobs on 9 hosts')).toBeInTheDocument()

    const failures = screen.getByRole('region', { name: 'Recent failures' })
    expect(within(failures).getAllByRole('link', { name: 'sitemap-generate.sh' }).length).toBeGreaterThan(0)
    expect(within(failures).getAllByRole('link', { name: 'pg-dump-s3.timer' }).length).toBeGreaterThan(0)
    expect(within(screen.getByRole('region', { name: 'Missed runs' })).getByRole('link', { name: 'vacuumdb' })).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Offline hosts' })).getByRole('link', { name: 'pi-garage' })).toBeInTheDocument()
  })

  it('draws the last 24 hours per host from the runs', async () => {
    renderApp('/')
    const activity = await screen.findByRole('region', { name: 'Last 24 hours' })
    expect(await within(activity).findByText(/\d+ runs · \d+ ?% succeeded/)).toBeInTheDocument()
    for (const host of ['web-1', 'db-1', 'backup-1', 'pi-garage']) {
      expect(within(activity).getByRole('link', { name: new RegExp(`^${host}`) })).toHaveAttribute('href', expect.stringMatching(/^\/hosts\/\d$/))
    }
  })

  it('invites to add a server when there is none', async () => {
    server.use(
      http.get('/api/overview', () =>
        HttpResponse.json({
          hosts: { total: 0, online: 0, offline: 0 },
          jobs: { total: 0, ok: 0, failing: 0, missed: 0, running: 0, unknown: 0 },
          recent_failures: [],
          missed: [],
          offline_hosts: [],
        }),
      ),
    )
    renderApp('/')
    expect(await screen.findByText('No servers yet')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add a Server' })).toHaveAttribute('href', '/agents?create=1')
    expect(screen.getByText('Run the install command')).toBeInTheDocument()
  })

  it('shows an error with a retry button', async () => {
    server.use(http.get('/api/overview', () => HttpResponse.json({ error: 'database is locked' }, { status: 500 })))
    renderApp('/')
    expect(await screen.findByRole('alert')).toHaveTextContent('database is locked')
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument()
  })

  it('speaks French', async () => {
    renderApp('/', { locale: 'fr' })
    expect(await screen.findByRole('heading', { level: 1, name: 'Vue d’ensemble' })).toBeInTheDocument()
    expect(await screen.findByRole('region', { name: 'Échecs récents' })).toBeInTheDocument()
  })

  it('speaks German', async () => {
    renderApp('/', { locale: 'de' })
    expect(await screen.findByRole('heading', { level: 1, name: 'Übersicht' })).toBeInTheDocument()
  })
})
