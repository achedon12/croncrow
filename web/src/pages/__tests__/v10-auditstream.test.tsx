import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { api } from '../../lib/api'
import { csvCell } from '../../mocks/v10auditstream'

describe('Audit log stream', () => {
  it('shows the delivery, refuses a private URL, generates a secret shown once for a new URL', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=export')
    const panel = (await screen.findByRole('heading', { name: 'Audit log stream' })).closest('section') ?? document.body
    expect(await within(panel as HTMLElement).findByText('Streaming')).toBeInTheDocument()
    const form = screen.getByRole('form', { name: 'Audit log stream' })
    const url = within(form).getByLabelText('Webhook URL')
    expect(url).toHaveValue('https://siem.example.com/hooks/croncrow')
    expect(within(form).getByRole('radio', { name: 'Keep' })).toBeChecked()

    await user.clear(url)
    await user.type(url, 'https://10.0.0.8/hook')
    // A new URL cannot keep the secret.
    expect(within(form).queryByRole('radio', { name: 'Keep' })).not.toBeInTheDocument()
    expect(within(form).getByText(/only used for the URL it was given with/)).toBeInTheDocument()
    await user.click(within(form).getByRole('button', { name: 'Save' }))
    expect(await within(form).findByText(/this address is not allowed/)).toBeInTheDocument()

    await user.clear(url)
    await user.type(url, 'https://archive.example.com/audit')
    await user.click(within(form).getByRole('button', { name: 'Save' }))
    const shown = await screen.findByRole('dialog', { name: 'Copy the signing secret' })
    const secret = within(shown).getByTestId('audit-stream-secret').textContent ?? ''
    expect(secret).toMatch(/whsec_[0-9a-f]{64}/)
    await user.click(within(shown).getByRole('button', { name: 'Done' }))
    expect(db.state.auditWebhook).toMatchObject({ url: 'https://archive.example.com/audit', enabled: true })
    expect(JSON.stringify(db.state)).not.toContain(secret.match(/whsec_[0-9a-f]{64}/)![0])
    expect(db.state.audit[0]).toMatchObject({ action: 'audit_webhook.update' })
    expect(db.state.audit[0]!.details).toContain('signing secret generated')
    expect(db.state.audit[0]!.details).not.toContain('/audit')

    // A given secret must be long enough.
    const again = screen.getByRole('form', { name: 'Audit log stream' })
    await user.click(within(again).getByRole('radio', { name: 'Enter' }))
    await user.type(within(again).getByLabelText('Secret'), 'short')
    await user.click(within(again).getByRole('button', { name: 'Save' }))
    expect(await within(again).findByText('16 characters or more.')).toBeInTheDocument()
  })

  it('sends a test entry and removes the stream', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=export')
    await screen.findByRole('form', { name: 'Audit log stream' })
    const heading = await screen.findByRole('heading', { name: 'Audit log stream' })
    const panel = heading.closest('section') as HTMLElement
    await user.click(within(panel).getByRole('button', { name: 'Send a test' }))
    expect(await screen.findByText('Test entry delivered.')).toBeInTheDocument()
    expect(db.state.audit[0]).toMatchObject({ action: 'audit_webhook.test' })
    await user.click(within(panel).getByRole('button', { name: 'Remove' }))
    await user.click(within(await screen.findByRole('alertdialog')).getByRole('button', { name: 'Remove' }))
    expect(await screen.findByText('Audit log stream removed.')).toBeInTheDocument()
    await waitFor(() => expect(db.state.auditWebhook?.url).toBe(''))
    expect(db.state.audit[0]).toMatchObject({ action: 'audit_webhook.delete' })
  })
})

describe('Audit log export', () => {
  it('offers a period and a format, with the list filters', async () => {
    const user = userEvent.setup()
    renderApp('/audit?action=user.&from=2026-03-01&to=2026-03-31')
    await user.click(await screen.findByRole('button', { name: 'Export' }))
    const dialog = await screen.findByRole('dialog', { name: 'Export the audit log' })
    expect(within(dialog).getByLabelText('From')).toHaveValue('2026-03-01')
    expect(within(dialog).getByText(/search and the action filter/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('radio', { name: 'JSON' }))
    const link = within(dialog).getByRole('link', { name: 'Download' })
    const href = new URL(link.getAttribute('href')!, 'http://localhost')
    expect(href.pathname).toBe('/api/audit/export')
    expect(href.searchParams.get('format')).toBe('json')
    expect(href.searchParams.get('action')).toBe('user.')
    expect(new Date(href.searchParams.get('from')!)).toEqual(new Date(2026, 2, 1))
    expect(new Date(href.searchParams.get('to')!)).toEqual(new Date(2026, 3, 1))

    // A period of more than 366 days, or upside down, cannot be downloaded.
    const from = within(dialog).getByLabelText('From')
    await user.clear(from)
    await user.type(from, '2024-01-01')
    expect(within(dialog).getByText('The period is 366 days at most.')).toBeInTheDocument()
    expect(within(dialog).queryByRole('link', { name: 'Download' })).not.toBeInTheDocument()
    expect(within(dialog).getByRole('button', { name: 'Download' })).toBeDisabled()
  })

  it('exports like the server: required period, formulas kept as text, recorded', async () => {
    const at = new Date(Date.UTC(2026, 2, 10, 12)).toISOString()
    db.state.audit.unshift({
      id: (db.state.audit[0]?.id ?? 0) + 1,
      at,
      user_id: null,
      actor: '@evil',
      action: 'channel.create',
      target_type: 'channel',
      target_id: 3,
      target: '=HYPERLINK("https://evil.example.com")',
      details: '+1',
      ip: '203.0.113.7',
    })
    const base = window.location.origin
    const bad = await fetch(new URL('/api/audit/export?format=csv&from=2026-03-01T00:00:00Z', base))
    expect(bad.status).toBe(400)
    const long = await fetch(new URL('/api/audit/export?format=csv&from=2025-01-01T00:00:00Z&to=2026-03-01T00:00:00Z', base))
    expect(long.status).toBe(400)
    const res = await fetch(new URL(api.auditExportUrl({ format: 'csv', from: '2026-03-10T00:00:00Z', to: '2026-03-11T00:00:00Z' }), base))
    expect(res.status).toBe(200)
    expect(res.headers.get('Content-Disposition')).toContain('croncrow-audit-20260310-20260311.csv')
    const text = await res.text()
    expect(text).toContain(`'@evil`)
    expect(text).toContain(`"'=HYPERLINK(""https://evil.example.com"")"`)
    expect(text).toContain(`'+1`)
    expect(db.state.audit[0]).toMatchObject({ action: 'audit.export' })
    expect(db.state.audit[0]!.details).toContain('csv, 2026-03-10T00:00:00Z to 2026-03-11T00:00:00Z, 1 entries')
    expect(csvCell('-2')).toBe(`'-2`)
    expect(csvCell('ok')).toBe('ok')
  })

  it('is for admins only', async () => {
    db.state.role = 'viewer'
    renderApp('/audit')
    expect(await screen.findByText('Only admins can read the audit log.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Export' })).not.toBeInTheDocument()
    const res = await fetch(new URL('/api/audit/export?format=csv&from=2026-03-10T00:00:00Z&to=2026-03-11T00:00:00Z', window.location.origin))
    expect(res.status).toBe(403)
  })
})
