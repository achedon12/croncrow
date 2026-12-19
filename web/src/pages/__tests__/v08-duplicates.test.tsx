import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

const ARTISAN = 'cd /var/www/shop && php artisan schedule:run >> /dev/null 2>&1'

describe('duplicates across hosts', () => {
  it('lists a duplicate, marks it as intended and shows it again', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/duplicates')
    const group = await screen.findByRole('article', { name: ARTISAN })
    expect(within(group).getByRole('link', { name: 'web-1' })).toHaveAttribute('href', '/hosts/1')
    expect(within(group).getByRole('link', { name: 'docker-1' })).toHaveAttribute('href', '/hosts/6')
    expect(within(group).getByText('2 hosts')).toBeInTheDocument()
    expect(screen.getByText('1 group to review')).toBeInTheDocument()

    await user.click(within(group).getByRole('button', { name: 'Mark as intended' }))
    const dialog = await screen.findByRole('dialog', { name: 'Mark this duplicate as intended' })
    await user.type(within(dialog).getByLabelText(/Why/), 'x'.repeat(501))
    expect(within(dialog).getByText('At most 500 characters.')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Why/))
    await user.type(within(dialog).getByLabelText(/Why/), 'Both nodes until the cut-over')
    await user.click(within(dialog).getByRole('button', { name: 'Mark as intended' }))
    expect(await screen.findByText('No duplicates')).toBeInTheDocument()
    const marks = Object.values(db.state.duplicateIntents ?? {})
    expect(marks).toHaveLength(1)
    expect(Object.keys(marks[0]!)).toEqual(['1', '40'])
    expect(Object.values(marks[0]!)).toEqual([
      expect.objectContaining({ note: 'Both nodes until the cut-over' }),
      expect.objectContaining({ note: 'Both nodes until the cut-over' }),
    ])

    await user.click(screen.getByRole('switch', { name: 'Show the groups marked as intended' }))
    const intended = await screen.findByRole('article', { name: ARTISAN })
    expect(within(intended).getByText('Both nodes until the cut-over')).toBeInTheDocument()
    await user.click(within(intended).getByRole('button', { name: 'Show again' }))
    await waitFor(() => expect(db.state.duplicateIntents).toEqual({}))
    await user.click(screen.getByRole('switch', { name: 'Show the groups marked as intended' }))
    expect(await within(await screen.findByRole('article', { name: ARTISAN })).findByRole('button', { name: 'Mark as intended' })).toBeInTheDocument()
  })

  it('links the duplicates from the jobs page and from the job', async () => {
    renderApp('/jobs')
    const link = await screen.findByRole('link', { name: /Duplicates/ })
    expect(link).toHaveAttribute('href', '/jobs/duplicates')
    expect(await within(link).findByText('1 duplicate to review')).toBeInTheDocument()
  })

  it('says on the job page where else it runs', async () => {
    renderApp('/jobs/40')
    expect(await screen.findByRole('link', { name: 'Also on 1 other host' })).toHaveAttribute('href', '/jobs/duplicates')
  })
})
