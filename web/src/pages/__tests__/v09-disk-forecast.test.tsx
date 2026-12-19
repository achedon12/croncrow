import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'

describe('disk forecast', () => {
  it('says when each disk will be full, draws the trend and raises the forecast alert', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/2')
    const panel = await screen.findByRole('region', { name: 'Health' })
    await within(panel).findByTestId('health-disks')
    // db-1's database disk (92 %, +0.45 point a day) is full in about 18 days, under its 30-day alert.
    const notes = within(panel).getAllByTestId('disk-forecast')
    expect(notes).toHaveLength(2)
    expect(notes[1]).toHaveTextContent(/Full in about 18 days/)
    expect(notes[1]).toHaveTextContent(/a day/)
    expect(notes[1]!.getAttribute('title')).toMatch(/R² 1\.00/)
    expect(within(panel).getAllByRole('status').some((s) => s.textContent?.includes('/var/lib/postgresql: full in less than 30 days'))).toBe(true)
    expect(within(panel).getAllByTestId('health-projection').length).toBeGreaterThan(0)
    expect(within(panel).getByText('Trend')).toBeInTheDocument()

    const form = within(panel).getByRole('form', { name: 'Disk forecast alert' })
    const input = within(form).getByLabelText('Alert when a disk will be full within (days)')
    expect(input).toHaveValue(30)
    await user.clear(input)
    await user.type(input, '91')
    expect(within(form).getByText('A whole number from 1 to 90.')).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, '7')
    await user.click(within(form).getByRole('button', { name: 'Save' }))
    expect(await screen.findByText('Disk forecast alert set at 7 days')).toBeInTheDocument()
    await waitFor(() => expect(within(panel).queryByText(/full in less than 30 days/)).not.toBeInTheDocument())

    await user.click(within(within(panel).getByRole('form', { name: 'Disk forecast alert' })).getByRole('button', { name: 'Turn off' }))
    expect(await screen.findByText('Disk forecast alert turned off')).toBeInTheDocument()
    await waitFor(() => expect(within(panel).getByLabelText('Alert when a disk will be full within (days)')).toHaveValue(null))
  })

  it('leaves the forecast alert to the team’s admins, the forecast shown to all', async () => {
    db.state.role = 'viewer'
    renderApp('/hosts/2')
    const panel = await screen.findByRole('region', { name: 'Health' })
    await within(panel).findByTestId('health-disks')
    expect(within(panel).getAllByTestId('disk-forecast')).toHaveLength(2)
    expect(within(panel).queryByLabelText('Alert when a disk will be full within (days)')).not.toBeInTheDocument()
  })

  it('refuses a bad window or setting like the server', async () => {
    const window = await fetch('/api/hosts/2/health?forecast_window=1y')
    expect(window.status).toBe(400)
    const bad = await fetch('/api/hosts/2', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': db.state.csrf },
      body: JSON.stringify({ disk_forecast_days: 0 }),
    })
    expect(bad.status).toBe(400)
    const ok = await fetch('/api/hosts/2/health?forecast_window=24h')
    const body = (await ok.json()) as { forecast_window: string; forecasts: { status: string }[] }
    expect(body.forecast_window).toBe('24h')
    expect(body.forecasts.map((f) => f.status)).toEqual(['filling', 'filling'])
  })
})
