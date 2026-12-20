import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('push checks', () => {
  it('lists checks and creates one, then shows its ping URL and snippets', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/checks')
    const list = await screen.findByRole('region', { name: 'Push checks' })
    expect(await within(list).findByRole('link', { name: 'Invoice export (Windows)' })).toHaveAttribute('href', '/jobs/902')
    expect(within(list).getByText('Every day')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'New Check' }))
    const dialog = await screen.findByRole('dialog', { name: 'New Check' })
    await user.click(within(dialog).getByRole('button', { name: 'Create Check' }))
    expect(within(dialog).getByText('Required.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'Laptop backup')
    const every = within(dialog).getByLabelText('Every')
    await user.clear(every)
    await user.type(every, '6')
    await user.selectOptions(within(dialog).getByLabelText('Unit'), 'hours')
    await user.click(within(dialog).getByRole('button', { name: 'Create Check' }))

    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/jobs\/\d+$/))
    const created = db.state.checks.find((c) => c.name === 'Laptop backup')
    expect(created).toMatchObject({ period_seconds: 6 * 3600, schedule: '' })
    expect(await screen.findByTestId('ping-url')).toHaveTextContent(`/ping/${created!.uuid}`)
    expect(screen.getByText('Every 6 hours')).toBeInTheDocument()
    expect(screen.getByTestId('ping-snippet')).toHaveTextContent('curl -fsS')
    await user.click(screen.getByRole('radio', { name: 'PowerShell' }))
    expect(screen.getByTestId('ping-snippet')).toHaveTextContent('Invoke-RestMethod')
    expect(screen.queryByRole('region', { name: 'Command' })).not.toBeInTheDocument()
  })

  it('rotates the URL and deletes a check', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/jobs/901')
    const before = db.state.checks.find((c) => c.id === 901)!.uuid
    expect(await screen.findByTestId('ping-url')).toHaveTextContent(before)
    await user.click(screen.getByRole('button', { name: 'New URL' }))
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Change the ping URL?' })).getByRole('button', { name: 'New URL' }))
    await waitFor(() => expect(screen.getByTestId('ping-url')).not.toHaveTextContent(before))

    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await user.click(within(await screen.findByRole('alertdialog', { name: /^Delete NAS snapshot/ })).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/checks'))
    expect(db.state.checks.some((c) => c.id === 901)).toBe(false)
  })
})

describe('job settings', () => {
  it('saves duration alerts, turns the badge on and offers a CSV export', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/10')
    const runtime = await screen.findByLabelText(/Maximum duration/)
    await user.type(runtime, '30')
    await user.click(within(runtime.closest('form')!).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.max_runtime_minutes).toBe(30))

    await user.selectOptions(screen.getByLabelText('Unusually slow runs'), '3')
    await waitFor(() => expect(db.state.jobPatches[10]?.slow_factor).toBe(3))

    expect(screen.getByRole('link', { name: /CSV/ })).toHaveAttribute('href', '/api/jobs/10/runs.csv')

    await user.click(screen.getByRole('button', { name: 'Turn On' }))
    const code = await screen.findByTestId('badge-code')
    expect(code.textContent).toMatch(/^!\[pg-backup\.sh status\]\(.+\/badge\/[\w-]{22}\.svg\)$/)
    await user.click(screen.getByRole('button', { name: 'Turn Off' }))
    await waitFor(() => expect(db.state.jobPatches[10]?.badge_id).toBeNull())
  })
})

describe('silences', () => {
  it('lists silences, silences everything for 4 hours and ends a silence', async () => {
    const user = userEvent.setup()
    renderApp('/silences')
    const list = await screen.findByRole('region', { name: 'Silences' })
    expect(await within(list).findByRole('link', { name: 'backup-1' })).toBeInTheDocument()
    expect(within(list).getByText(/Disk replacement/)).toBeInTheDocument()
    // The weekly demo window silences everything on Sundays from 02:00.
    expect(screen.getByRole('status')).toHaveTextContent(/A silence is active|All alerts are silenced until/)

    await user.click(screen.getByRole('button', { name: 'New Silence' }))
    const dialog = await screen.findByRole('dialog', { name: 'New Silence' })
    await user.click(within(dialog).getByRole('radio', { name: '4 hr' }))
    await user.type(within(dialog).getByLabelText(/Reason/), 'Datacenter move')
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    await waitFor(() => expect(db.state.silences).toHaveLength(4))
    expect(db.state.silences[3]).toMatchObject({ scope: 'all', reason: 'Datacenter move' })
    expect(await screen.findByText(/All alerts are silenced until/)).toBeInTheDocument()

    await user.click(within(list).getAllByRole('button', { name: 'End this silence' })[0]!)
    await user.click(within(await screen.findByRole('alertdialog', { name: 'End this silence?' })).getByRole('button', { name: 'End' }))
    await waitFor(() => expect(db.state.silences).toHaveLength(3))
  })

  it('creates a weekly window from a host page', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/1')
    await user.click(await screen.findByRole('button', { name: 'Silence' }))
    const dialog = await screen.findByRole('dialog', { name: 'Silence web-1' })
    await user.click(within(dialog).getByRole('radio', { name: 'Every week' }))
    await user.click(within(dialog).getByRole('checkbox', { name: 'Sun' }))
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    expect(within(dialog).getByText('Pick at least one day.')).toBeInTheDocument()
    await user.click(within(dialog).getByRole('checkbox', { name: 'Sat' }))
    await user.click(within(dialog).getByRole('button', { name: 'Start Silence' }))
    await waitFor(() => expect(db.state.silences).toHaveLength(4))
    expect(db.state.silences[3]).toMatchObject({ scope: 'host', host_id: 1, weekly: { days: [6], start: '02:00', duration_minutes: 120 } })
  })

  it('marks silenced alerts and shows push checks as such', async () => {
    renderApp('/alerts')
    expect(await screen.findByText('Silenced, not sent')).toBeInTheDocument()
    const push = screen.getByRole('link', { name: 'Invoice export (Windows)' }).closest('li')!
    expect(within(push).getByRole('link', { name: 'Push check' })).toHaveAttribute('href', '/checks')
  })
})

describe('calendar', () => {
  it('shows upcoming runs per host, and switches to 7 days', async () => {
    const user = userEvent.setup()
    renderApp('/calendar')
    const web = await screen.findByRole('region', { name: 'web-1' })
    expect(within(web).getByRole('link', { name: 'artisan schedule:run' })).toBeInTheDocument()
    expect(within(web).getByText(/Runs often/)).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'pi-garage' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('radio', { name: 'Next 7 days' }))
    const db1 = await screen.findByRole('region', { name: 'db-1' })
    expect(await within(db1).findByRole('link', { name: 'vacuumdb' })).toBeInTheDocument()
  })
})

describe('outdated agents', () => {
  it('flags old agents and gives the upgrade command', async () => {
    renderApp('/hosts')
    const card = (await screen.findByRole('link', { name: 'backup-1' })).closest('li')!
    expect(within(card).getByText('Update')).toBeInTheDocument()
    const web = screen.getByRole('link', { name: 'web-1' }).closest('li')!
    expect(within(web).queryByText('Update')).not.toBeInTheDocument()
  })

  it('shows the upgrade command on the host page', async () => {
    renderApp('/hosts/3')
    expect(await screen.findByTestId('upgrade-command')).toHaveTextContent("curl -fsSL 'https://croncrow.example.com/install.sh' | sudo sh")
  })
})

describe('settings', () => {
  it('creates an API token, shows it once, and revokes it', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=tokens')
    expect(await screen.findByText('No API tokens')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Create Token' }))
    const dialog = await screen.findByRole('dialog', { name: 'Create Token' })
    await user.type(within(dialog).getByLabelText('Name'), 'Grafana')
    await user.click(within(dialog).getByRole('button', { name: 'Create Token' }))
    const created = await screen.findByRole('dialog', { name: 'Token created' })
    expect(within(created).getByTestId('api-token').textContent).toMatch(/^ccro_/)
    await user.click(within(created).getByRole('button', { name: 'Done' }))
    expect(await screen.findByText('Grafana')).toBeInTheDocument()
    expect(screen.queryByText(/^ccro_\w{20,}/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Revoke Grafana' }))
    await user.click(within(await screen.findByRole('alertdialog', { name: 'Revoke Grafana?' })).getByRole('button', { name: 'Revoke' }))
    await waitFor(() => expect(db.state.apiTokens).toHaveLength(0))
  })

  it('shows the exact statistics body and turns sharing off', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const body = await screen.findByTestId('stats-body')
    expect(body).toHaveTextContent('"project": "croncrow"')
    expect(body.textContent).not.toMatch(/web-1|example\.com\/install/)
    await user.click(screen.getByRole('switch', { name: /Share anonymous statistics/ }))
    await waitFor(() => expect(db.state.stats.enabled).toBe(false))
    expect(await screen.findByText('Nothing is sent.')).toBeInTheDocument()
  })

  it('saves the default slow factor', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    await user.selectOptions(await screen.findByLabelText('Unusually slow runs'), '5')
    await user.click(screen.getAllByRole('button', { name: 'Save' })[0]!)
    await waitFor(() => expect(db.state.settings.slow_factor).toBe(5))
  })
})

describe('statistics notice', () => {
  it('asks once on the overview', async () => {
    const user = userEvent.setup()
    renderApp('/')
    const notice = await screen.findByRole('complementary', { name: 'Anonymous statistics' })
    await user.click(within(notice).getByRole('button', { name: 'OK' }))
    await waitFor(() => expect(db.state.stats.notice).toBe(false))
    expect(db.state.stats.enabled).toBe(true)
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Anonymous statistics' })).not.toBeInTheDocument())
  })

  it('turns statistics off from the notice', async () => {
    const user = userEvent.setup()
    renderApp('/')
    const notice = await screen.findByRole('complementary', { name: 'Anonymous statistics' })
    await user.click(within(notice).getByRole('button', { name: 'Turn Off' }))
    await waitFor(() => expect(db.state.stats.enabled).toBe(false))
    expect(await within(notice).findByText(/Turned off/)).toBeInTheDocument()
  })
})

describe('new channels', () => {
  it('asks Telegram for a bot token and a chat id', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.selectOptions(within(dialog).getByLabelText('Type'), 'telegram')
    expect(within(dialog).getByLabelText('Bot token')).toHaveAttribute('type', 'password')
    expect(within(dialog).getByLabelText('Chat ID')).toBeInTheDocument()
  })
})
