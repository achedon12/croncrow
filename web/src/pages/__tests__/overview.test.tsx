import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { server } from '../../test/server'

describe('overview', () => {
  it('shows tiles, failures, missed runs and offline hosts', async () => {
    renderApp('/')
    const failing = await screen.findByRole('link', { name: /Failing/ })
    expect(failing).toHaveAttribute('href', '/jobs?status=failing')
    expect(failing).toHaveTextContent('2')
    expect(screen.getByRole('link', { name: /Hosts online/ })).toHaveTextContent('3/ 4')

    const failures = screen.getByRole('region', { name: 'Recent failures' })
    expect(within(failures).getAllByRole('link', { name: 'sitemap-generate.sh' }).length).toBeGreaterThan(0)
    expect(within(failures).getAllByRole('link', { name: 'pg-dump-s3.timer' }).length).toBeGreaterThan(0)
    expect(within(screen.getByRole('region', { name: 'Missed runs' })).getByRole('link', { name: 'vacuumdb' })).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: 'Offline hosts' })).getByRole('link', { name: 'pi-garage' })).toBeInTheDocument()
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
    expect(screen.getByRole('link', { name: 'Add a Server' })).toHaveAttribute('href', '/agents')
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
})
