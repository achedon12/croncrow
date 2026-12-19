import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

describe('Kubernetes CronJobs and Ofelia jobs', () => {
  it('shows a CronJob with its namespace, image and zone', async () => {
    renderApp('/jobs/26')
    expect(await screen.findByRole('heading', { level: 1, name: 'nightly-report' })).toBeInTheDocument()
    expect(screen.getAllByText('Kubernetes CronJob').length).toBeGreaterThan(0)
    expect(screen.getByText('reporting')).toBeInTheDocument()
    expect(screen.getByText('registry.example.com/acme/report:1.4.2')).toBeInTheDocument()
    const schedule = screen.getByRole('region', { name: 'Schedule' })
    expect(within(schedule).getByText('Every day at 02:30')).toBeInTheDocument()
    expect(within(schedule).getByText('Europe/Paris')).toBeInTheDocument()
    expect(within(schedule).getAllByRole('listitem')).toHaveLength(5)
  })

  it('says a suspended CronJob expects no run', async () => {
    renderApp('/jobs/28')
    expect(await screen.findByRole('heading', { level: 1, name: 'cleanup-uploads' })).toBeInTheDocument()
    expect(screen.getAllByText('Suspended').length).toBeGreaterThan(0)
    expect(screen.getByText(/This CronJob is suspended in Kubernetes/)).toBeInTheDocument()
    expect(screen.getByText('None while the CronJob is suspended.')).toBeInTheDocument()
  })

  it('shows an Ofelia job with its container and interval', async () => {
    renderApp('/jobs/29')
    expect(await screen.findByRole('heading', { level: 1, name: 'reload' })).toBeInTheDocument()
    expect(screen.getByText('web-nginx-1')).toBeInTheDocument()
    expect(screen.getByText('Every day at 04:00')).toBeInTheDocument()
    expect(screen.getByText('0 0 4 * * *')).toBeInTheDocument()
  })

  it('filters by the new types, with their tags in the list', async () => {
    const user = userEvent.setup()
    renderApp('/jobs')
    await screen.findByText('55 jobs')
    await user.selectOptions(screen.getByLabelText('Type'), 'k8s-cronjob')
    expect(await screen.findByText('3 jobs')).toBeInTheDocument()
    const table = screen.getAllByRole('table')[0]!
    const row = within(table).getByRole('link', { name: 'cleanup-uploads' }).closest('tr')!
    expect(within(row).getByText('Suspended')).toBeInTheDocument()

    await user.selectOptions(screen.getByLabelText('Type'), 'ofelia')
    expect(await screen.findByText('2 jobs')).toBeInTheDocument()
    expect(within(screen.getAllByRole('table')[0]!).getByText('Every 6 hours')).toBeInTheDocument()
  })
})
