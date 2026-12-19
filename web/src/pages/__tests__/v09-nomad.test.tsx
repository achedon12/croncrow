import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { humanizeSchedule, nomadToGoCron } from '../../lib/schedule'

describe('Nomad periodic jobs', () => {
  it('shows a job with its namespace, job ID, spec, zone and overlap setting', async () => {
    renderApp('/jobs/41')
    expect(await screen.findByRole('heading', { level: 1, name: 'nightly-invoices' })).toBeInTheDocument()
    expect(screen.getAllByText('Nomad periodic job').length).toBeGreaterThan(0)
    const command = screen.getByRole('region', { name: 'Command' })
    expect(within(command).getByText('billing')).toBeInTheDocument()
    expect(within(command).getByText('Job ID')).toBeInTheDocument()
    expect(within(command).getByText('Overlapping runs')).toBeInTheDocument()
    expect(within(command).getByText(/Prohibited: no run starts/)).toBeInTheDocument()
    expect(within(command).getByText('registry.example.com/acme/invoices:2.3.0')).toBeInTheDocument()
    const schedule = screen.getByRole('region', { name: 'Schedule' })
    expect(within(schedule).getByText('Every day at 01:30')).toBeInTheDocument()
    expect(within(schedule).getByText('0 30 1 * * * *')).toBeInTheDocument()
    expect(within(schedule).getByText('Europe/Paris')).toBeInTheDocument()
    expect(screen.getByText(/the agent only reads them/)).toBeInTheDocument()
  })

  it('says a stopped job expects no run', async () => {
    renderApp('/jobs/42')
    expect(await screen.findByRole('heading', { level: 1, name: 'search-reindex' })).toBeInTheDocument()
    expect(screen.getAllByText('Stopped').length).toBeGreaterThan(0)
    expect(screen.getByText(/This job is stopped in Nomad/)).toBeInTheDocument()
    expect(screen.getByText('None while the job is stopped.')).toBeInTheDocument()
    expect(screen.getByText('Allowed')).toBeInTheDocument()
  })

  it('filters the job list by the new type', async () => {
    const user = userEvent.setup()
    renderApp('/jobs')
    await screen.findByText('55 jobs')
    await user.selectOptions(screen.getByLabelText('Type'), 'nomad')
    expect(await screen.findByText('2 jobs')).toBeInTheDocument()
    const table = screen.getAllByRole('table')[0]!
    expect(within(table).getByRole('link', { name: 'nightly-invoices' })).toBeInTheDocument()
  })

  it('shows the job in French', async () => {
    renderApp('/jobs/41', { locale: 'fr' })
    expect(await screen.findByRole('heading', { level: 1, name: 'nightly-invoices' })).toBeInTheDocument()
    expect(screen.getAllByText('Tâche périodique Nomad').length).toBeGreaterThan(0)
  })
})

describe('Nomad specs in plain words', () => {
  it('reads 5, 6 and 7 fields and macros as Nomad does', () => {
    expect(nomadToGoCron('30 2 * * *')).toBe('30 2 * * *')
    expect(nomadToGoCron('30 2 * * * *')).toBe('30 2 * * *')
    expect(nomadToGoCron('0 30 2 * * * *')).toBe('0 30 2 * * *')
    expect(nomadToGoCron('@daily')).toBe('@daily')
    expect(nomadToGoCron('0 3 * * * 2027')).toBeNull()
    expect(nomadToGoCron('@every 1h')).toBeNull()
    expect(humanizeSchedule('30 2 * * * *', 'nomad', 'en')).toBe('Every day at 02:30')
    expect(humanizeSchedule('0 3 * * * 2027', 'nomad', 'en')).toBeNull()
    expect(humanizeSchedule('0 1 * * *; 0 3 * * *', 'nomad', 'en')).toContain('01:00')
  })
})
