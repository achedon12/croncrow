import { describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('reports', () => {
  it('shows totals, rankings and tables, with CSV links and printing', async () => {
    const user = userEvent.setup()
    const print = vi.spyOn(window, 'print').mockImplementation(() => {})
    const { router } = renderApp('/reports')
    const byJob = await screen.findByRole('region', { name: 'By job' })
    expect(within(byJob).getByRole('link', { name: 'sitemap-generate.sh' })).toHaveAttribute('href', '/jobs/2')
    expect(screen.getByRole('region', { name: 'Most failing jobs' })).toHaveTextContent('sitemap-generate.sh')
    expect(screen.getByRole('region', { name: 'Slowest jobs' })).toHaveTextContent(/p95/)
    expect(screen.getByRole('region', { name: 'By host' })).toHaveTextContent('web-1')
    expect(screen.getByRole('region', { name: 'By tag' })).toHaveTextContent('prod')
    expect(screen.getByText('Success rate', { selector: 'dt' })).toBeInTheDocument()
    expect(within(byJob).getByRole('link', { name: 'Download the report by job as CSV' })).toHaveAttribute('href', '/api/reports.csv?days=30&group=jobs')

    await user.click(screen.getByRole('radio', { name: '7 days' }))
    expect(router.state.location.search).toBe('?days=7')
    await user.selectOptions(screen.getByLabelText('Tag'), 'prod')
    expect(router.state.location.search).toBe('?days=7&tag=prod')
    await waitFor(() =>
      expect(screen.getByRole('link', { name: 'Download the report by host as CSV' })).toHaveAttribute('href', '/api/reports.csv?days=7&tag=prod&group=hosts'),
    )

    await user.click(screen.getByRole('button', { name: 'Print' }))
    expect(print).toHaveBeenCalled()
    print.mockRestore()
  })

  it('serves the CSV export', async () => {
    const response = await fetch('/api/reports.csv?days=30&group=tags')
    const text = await response.text()
    expect(text.split('\n')[0]).toBe('tag,jobs,runs,success,failed,missed,unknown,success_rate,on_time_rate')
    expect(text).toMatch(/\nprod,\d+,/)
  })
})

describe('audit log', () => {
  it('lists the changes and filters them', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/audit')
    const table = await screen.findByRole('table', { name: 'Audit log' })
    expect(within(table).getByText('job.run_now')).toBeInTheDocument()
    expect(within(table).getAllByText('203.0.113.7').length).toBeGreaterThan(0)
    expect(within(table).getByText('the link sent to #infra-alerts')).toBeInTheDocument()

    await user.selectOptions(screen.getByLabelText('Action'), 'escalation.')
    expect(router.state.location.search).toBe('?action=escalation.')
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Audit log' })).queryByText('job.run_now')).not.toBeInTheDocument())
    expect(within(screen.getByRole('table', { name: 'Audit log' })).getAllByText('escalation.create')).toHaveLength(2)

    await user.type(screen.getByRole('searchbox', { name: 'Search the audit log' }), 'phone')
    await waitFor(() => expect(within(screen.getByRole('table', { name: 'Audit log' })).getAllByRole('row')).toHaveLength(2))

    await user.click(screen.getByRole('button', { name: 'Clear Filters' }))
    expect(router.state.location.search).toBe('')
  })

  it('filters by dates', async () => {
    const day = (ago: number) => {
      const d = new Date(Date.now() - ago * 86_400_000)
      return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
    }
    renderApp(`/audit?from=${day(25)}&to=${day(13)}`)
    const table = await screen.findByRole('table', { name: 'Audit log' })
    await waitFor(() => expect(within(table).queryByText('job.run_now')).not.toBeInTheDocument())
    expect(within(table).getByText('status_page.create')).toBeInTheDocument()
    expect(db.state.audit.length).toBeGreaterThan(within(table).getAllByRole('row').length)
  })

  it('is for admins only', async () => {
    db.state.role = 'viewer'
    renderApp('/audit')
    expect(await screen.findByText('Only admins can read the audit log.')).toBeInTheDocument()
  })
})
