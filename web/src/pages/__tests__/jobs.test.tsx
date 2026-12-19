import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

const table = () => screen.getAllByRole('table')[0]!

describe('jobs list', () => {
  it('lists jobs with their schedule in plain words', async () => {
    renderApp('/jobs')
    expect(await screen.findByText('55 jobs')).toBeInTheDocument()
    const row = within(table()).getByRole('link', { name: 'pg-backup.sh' }).closest('tr')!
    expect(within(row).getByText('Every day at 03:30')).toBeInTheDocument()
    expect(within(row).getByText('30 3 * * *')).toBeInTheDocument()
    expect(within(row).getByText('OK')).toBeInTheDocument()
  })

  it('filters by status, type, host and search, and keeps them in the URL', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs')
    await screen.findByText('55 jobs')

    await user.click(screen.getByRole('button', { name: /^Failing/ }))
    expect(await screen.findByText('4 jobs')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^Failing/ })).toHaveAttribute('aria-pressed', 'true')
    expect(router.state.location.search).toBe('?status=failing')

    await user.selectOptions(screen.getByLabelText('Type'), 'timer')
    expect(await screen.findByText('1 job')).toBeInTheDocument()
    expect(within(table()).getByRole('link', { name: 'pg-dump-s3.timer' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(await screen.findByText('55 jobs')).toBeInTheDocument()

    await user.selectOptions(await screen.findByLabelText('Host'), '3')
    expect(await screen.findByText('10 jobs')).toBeInTheDocument()

    await user.type(screen.getByLabelText('Search jobs'), 'restic')
    await waitFor(() => expect(router.state.location.search).toBe('?host=3&q=restic'))
    expect(await screen.findByText('2 jobs')).toBeInTheDocument()
  })

  it('says when nothing matches', async () => {
    renderApp('/jobs?q=zzzz')
    expect(await screen.findByText('No jobs match these filters')).toBeInTheDocument()
  })

  it('paginates', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs')
    await screen.findByText('55 jobs')
    expect(screen.getByText('1–25 of 55')).toBeInTheDocument()
    await router.navigate('/jobs?page=2')
    expect(await screen.findByText('26–50 of 55', {}, { timeout: 8000 })).toBeInTheDocument()
    await router.navigate('/jobs?page=4')
    expect(await screen.findByText('No jobs match these filters', {}, { timeout: 8000 })).toBeInTheDocument()
    void user
  }, 15_000)
})
