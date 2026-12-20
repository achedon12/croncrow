import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import type { MockICalFeed } from '../../mocks/v10icalfeeds'

const feed = (id: number, extra: Partial<MockICalFeed> = {}): MockICalFeed => ({
  id,
  user_id: db.state.users[0]?.id ?? 1,
  name: `Feed ${id}`,
  prefix: 'ccal_abcd',
  team_id: null,
  host_id: null,
  tag: '',
  runs: true,
  holidays: true,
  freezes: true,
  days: 14,
  created_at: new Date().toISOString(),
  last_fetched_at: null,
  ...extra,
})

describe('calendar subscriptions', () => {
  it('creates a subscription, shows its URL once, lists it and revokes it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=account')
    const panel = (await screen.findByRole('heading', { name: 'Calendar subscriptions' })).closest('section') ?? document.body
    expect(await within(panel as HTMLElement).findByText('No calendar subscription yet')).toBeInTheDocument()

    await user.click(within(panel as HTMLElement).getByRole('button', { name: 'New subscription' }))
    const dialog = await screen.findByRole('dialog', { name: 'New subscription' })
    await user.type(within(dialog).getByLabelText('Name'), 'On call')
    await user.selectOptions(within(dialog).getByLabelText('Team'), 'Default')
    await user.clear(within(dialog).getByLabelText('Days ahead'))
    await user.type(within(dialog).getByLabelText('Days ahead'), '7')
    await user.click(within(dialog).getByRole('checkbox', { name: 'Freeze periods' }))
    await user.click(within(dialog).getByRole('button', { name: 'New subscription' }))

    const created = await screen.findByRole('dialog', { name: 'Subscription created' })
    expect(within(created).getByTestId('ical-url').textContent).toMatch(/^http:\/\/localhost(:\d+)?\/ical\/ccal_[\w-]{32}\.ics$/)
    expect(within(created).getByText(/shown only once/)).toBeInTheDocument()
    expect(db.state.icalFeeds).toHaveLength(1)
    expect(db.state.icalFeeds?.[0]).toMatchObject({ name: 'On call', team_id: 1, days: 7, runs: true, holidays: true, freezes: false })
    expect(db.state.audit[0]).toMatchObject({ action: 'ical_feed.create', target: 'On call' })
    await user.click(within(created).getByRole('button', { name: 'Done' }))

    // The list: no URL, the filters as badges.
    const row = (await screen.findByText('On call')).closest('li')!
    expect(within(row).getByText(/^ccal_[\w-]{4}…$/)).toBeInTheDocument()
    expect(within(row).getByText('Team: Default')).toBeInTheDocument()
    expect(within(row).getByText('7 days ahead')).toBeInTheDocument()
    expect(within(row).getByText('Never')).toBeInTheDocument()
    expect(within(row).queryByText('Freeze periods')).not.toBeInTheDocument()
    expect(screen.queryByText(/\/ical\/ccal_/)).not.toBeInTheDocument()

    await user.click(within(row).getByRole('button', { name: 'Revoke the subscription On call' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Revoke' }))
    expect(await screen.findByText('Subscription revoked')).toBeInTheDocument()
    await waitFor(() => expect(db.state.icalFeeds).toHaveLength(0))
    expect(db.state.audit[0]).toMatchObject({ action: 'ical_feed.revoke', target: 'On call' })
  })

  it('checks the form before sending it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=account')
    await user.click(await screen.findByRole('button', { name: 'New subscription' }))
    const dialog = await screen.findByRole('dialog', { name: 'New subscription' })
    await user.clear(within(dialog).getByLabelText('Days ahead'))
    await user.type(within(dialog).getByLabelText('Days ahead'), '40')
    for (const name of ['Expected runs', 'Holidays', 'Freeze periods']) await user.click(within(dialog).getByRole('checkbox', { name }))
    await user.click(within(dialog).getByRole('button', { name: 'New subscription' }))
    expect(await within(dialog).findByText('Required.')).toBeInTheDocument()
    expect(within(dialog).getByText('Between 1 and 31.')).toBeInTheDocument()
    expect(within(dialog).getByText('Choose runs, holidays or freeze periods.')).toBeInTheDocument()
    expect(db.state.icalFeeds ?? []).toHaveLength(0)
  })

  it('lets a viewer subscribe, and stops at ten subscriptions', async () => {
    db.state.role = 'viewer'
    db.state.icalFeeds = Array.from({ length: 9 }, (_, i) => feed(i + 1))
    const user = userEvent.setup()
    renderApp('/settings?tab=account')
    await screen.findByText('Feed 9')
    await user.click(screen.getByRole('button', { name: 'New subscription' }))
    const dialog = await screen.findByRole('dialog', { name: 'New subscription' })
    await user.type(within(dialog).getByLabelText('Name'), 'Tenth')
    await user.click(within(dialog).getByRole('button', { name: 'New subscription' }))
    await user.click(within(await screen.findByRole('dialog', { name: 'Subscription created' })).getByRole('button', { name: 'Done' }))
    expect(await screen.findByText('Tenth')).toBeInTheDocument()
    expect(db.state.icalFeeds).toHaveLength(10)
    expect(screen.getByRole('button', { name: 'New subscription' })).toBeDisabled()
    expect(screen.getByText('At most 10 subscriptions per account: revoke one to make another.')).toBeInTheDocument()
  })

  it('links the calendar page to the subscriptions', async () => {
    renderApp('/calendar')
    expect(await screen.findByRole('link', { name: 'Subscribe' })).toHaveAttribute('href', '/settings?tab=account#ical-feeds')
  })
})
