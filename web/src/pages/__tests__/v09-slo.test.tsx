import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('reliability objectives', () => {
  it('lists the objectives with their status and error budget', async () => {
    renderApp('/slos')
    await screen.findByRole('heading', { level: 1, name: 'Reliability' })
    const list = await screen.findByRole('region', { name: 'Reliability' })
    for (const name of ['Database dumps', 'Backups', 'Default team schedules']) {
      expect(within(list).getByRole('link', { name })).toBeInTheDocument()
    }
    expect(within(list).getAllByText(/^(Healthy|At risk|Exhausted)$/)).toHaveLength(3)
    expect(within(list).getAllByRole('meter', { name: 'Error budget left' })).toHaveLength(3)
    expect(within(list).getByText('backups')).toBeInTheDocument()
    expect(within(list).getByText('Every job of Default')).toBeInTheDocument()
    expect(within(list).getAllByText(/^Burn rate ×/).length).toBe(3)
  })

  it('creates an objective on a job, after refusing one without objectives', async () => {
    const user = userEvent.setup()
    renderApp('/slos')
    await user.click(await screen.findByRole('button', { name: 'New objective' }))
    const dialog = await screen.findByRole('dialog', { name: 'New reliability objective' })
    await user.type(within(dialog).getByLabelText('Name'), 'Sitemap')
    await user.type(within(dialog).getByLabelText('Find a job'), 'sitemap')
    await waitFor(() => expect(within(dialog).getAllByRole('option').length).toBeGreaterThan(1))
    const job = within(dialog).getByRole('option', { name: /^sitemap-generate\.sh/ }) as HTMLOptionElement
    await user.selectOptions(within(dialog).getByLabelText('Job'), job.value)
    await user.clear(within(dialog).getByLabelText(/^Success rate objective/))
    await user.clear(within(dialog).getByLabelText(/^Punctuality objective/))
    await user.click(within(dialog).getByRole('button', { name: 'Create objective' }))
    expect(await within(dialog).findByText('Set a success rate, a punctuality objective or both.')).toBeInTheDocument()

    await user.type(within(dialog).getByLabelText(/^Success rate objective/), '120')
    await user.click(within(dialog).getByRole('button', { name: 'Create objective' }))
    expect(await within(dialog).findByText('A percentage between 50 and 100, with at most 3 decimals.')).toBeInTheDocument()

    await user.clear(within(dialog).getByLabelText(/^Success rate objective/))
    await user.type(within(dialog).getByLabelText(/^Success rate objective/), '99.9')
    await user.type(within(dialog).getByLabelText(/^When the burn rate reaches/), '6')
    await user.click(within(dialog).getByRole('button', { name: 'Create objective' }))
    await waitFor(() => expect(db.state.slos).toHaveLength(4))
    expect(db.state.slos!.at(-1)).toMatchObject({ name: 'Sitemap', target: 'job', job_id: Number(job.value), success_objective: 99.9, punctuality_objective: null, alert_burn_rate: 6 })
    expect(await screen.findByRole('link', { name: 'Sitemap' })).toBeInTheDocument()
  })

  it('shows an objective with its reports and budget chart, and deletes it', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/slos/1')
    await screen.findByRole('heading', { level: 1, name: 'Database dumps' })
    expect(screen.getByRole('heading', { name: 'Success rate' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Punctuality' })).toBeInTheDocument()
    expect(await screen.findByTestId('slo-budget-chart')).toBeInTheDocument()
    expect(screen.getByText('Alert at 20%')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Delete objective' }))
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Delete objective' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/slos'))
    expect(db.state.slos!.some((s) => s.id === 1)).toBe(false)
  })

  it('lets viewers read objectives but not change them', async () => {
    db.state.role = 'viewer'
    renderApp('/slos/1')
    await screen.findByRole('heading', { level: 1, name: 'Database dumps' })
    expect(screen.queryByRole('button', { name: 'Edit objective' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete objective' })).not.toBeInTheDocument()
  })

  it('hides the new objective button from viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/slos')
    await screen.findByRole('link', { name: 'Database dumps' })
    expect(screen.queryByRole('button', { name: 'New objective' })).not.toBeInTheDocument()
  })

  it('shows the objectives covering a job on its page', async () => {
    renderApp('/jobs/13')
    const panel = await screen.findByRole('region', { name: 'Reliability objectives' })
    expect(await within(panel).findByRole('link', { name: 'Database dumps' })).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: 'Backups' })).toBeInTheDocument()
    expect(within(panel).getByRole('link', { name: 'Default team schedules' })).toBeInTheDocument()
    expect(within(panel).getByText(/Through the tag backups/)).toBeInTheDocument()
  })
})
