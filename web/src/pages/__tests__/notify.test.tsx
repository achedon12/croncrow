import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'
import { renderTemplate } from '../../mocks/notify'

async function openNewWebhook(user: ReturnType<typeof userEvent.setup>) {
  renderApp('/notifications')
  await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
  const dialog = await screen.findByRole('dialog', { name: 'New channel' })
  await user.selectOptions(within(dialog).getByLabelText('Type'), 'webhook')
  await user.type(within(dialog).getByLabelText('Name'), 'Home Assistant')
  await user.type(within(dialog).getByLabelText('URL'), 'https://ha.example.com/api/webhook/croncrow-alerts')
  return dialog
}

describe('webhook body templates', () => {
  it('previews a template, then saves it with its headers', async () => {
    const user = userEvent.setup()
    const dialog = await openNewWebhook(user)
    expect(within(dialog).queryByLabelText('Body template')).not.toBeVisible()
    await user.click(within(dialog).getByText('Custom body and headers'))
    const template = within(dialog).getByLabelText('Body template')
    expect(within(dialog).getByRole('button', { name: 'Preview' })).toBeDisabled()

    // Braces are special to user-event: paste the text instead.
    await user.click(template)
    await user.paste('{"job": {{json .job_label}}, "code": {{.exit_code}}}')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByLabelText('Rendered body')).toHaveTextContent('{"job": "backup", "code": 1}')

    await user.click(within(dialog).getByLabelText('Headers'))
    await user.paste('Authorization: Bearer s3cret')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({
      type: 'webhook',
      name: 'Home Assistant',
      config: { template: '{"job": {{json .job_label}}, "code": {{.exit_code}}}', headers: 'Authorization: Bearer s3cret' },
    })
  })

  it('shows template errors in the preview and on save', async () => {
    server.use(http.post('/api/channels', () => HttpResponse.json({ error: 'template: body:1: unclosed action' }, { status: 400 })))
    const user = userEvent.setup()
    const dialog = await openNewWebhook(user)
    await user.click(within(dialog).getByText('Custom body and headers'))
    await user.click(within(dialog).getByLabelText('Body template'))
    await user.paste('{"t": {{.title}}}')
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }))
    expect(await within(dialog).findByText(/not valid JSON/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/unclosed action/)).toBeInTheDocument()
  })

  it('keeps masked header values when editing', async () => {
    db.state.channels.push({
      id: 50,
      type: 'webhook',
      name: 'HA',
      config: { url: 'https://ha.example.com/api/webhook/x', headers: 'Authorization: Bearer s3cret\nX-Team: ops' },
      events: ['failure'],
      enabled: true,
    })
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit HA' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    const headers = within(dialog).getByLabelText('Headers')
    expect(headers).toBeVisible()
    expect(headers).toHaveValue('Authorization: ••••\nX-Team: ••••')
    expect(within(dialog).getByText(/Values shown as •••• keep the saved ones/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.id === 50)?.config.headers).toBe('Authorization: Bearer s3cret\nX-Team: ops')
  })

  it('renders the common template subset in the mock like the server', () => {
    const now = new Date('2026-12-14T08:00:00Z')
    expect(renderTemplate('{{range .digest.top_failing}}{{.job_label}}={{.failures}};{{end}}', 'text/plain', 'digest', now)).toEqual({
      body: 'backup=3;nightly-report=1;',
    })
    expect(renderTemplate('{{if .digest}}{{.digest.runs}}{{else}}none{{end}}', 'text/plain', 'failure', now)).toEqual({ body: 'none' })
    expect(renderTemplate('{{with .digest}}{{.runs}}{{end}}', 'text/plain', 'digest', now)).toEqual({ error: expect.stringContaining('with') })
    expect(renderTemplate('{{$x := .title}}', 'text/plain', 'digest', now)).toEqual({ error: expect.stringContaining('variables') })
    expect(renderTemplate('{{print .title}}', 'text/plain', 'digest', now)).toEqual({ error: expect.stringContaining('print') })
    expect(renderTemplate('{{.command}}', 'text/plain', 'failure', now)).toEqual({ error: expect.stringContaining('no entry for key') })
    expect(renderTemplate('{{range .job_id}}{{end}}', 'text/plain', 'failure', now)).toEqual({ error: expect.stringContaining('range only') })
    expect(renderTemplate('{{json (upper .title)}}', 'text/plain', 'failure', now)).toEqual({ error: expect.any(String) })
    const refused = [
      '{{range .digest.slowest}}{{range $.digest.top_failing}}{{end}}{{end}}',
      '{{range .digest.slowest}}{{with $.digest}}{{end}}{{end}}',
      '{{range .digest.slowest}}{{$d := .host}}{{end}}',
      '{{range $i, $h := .digest.slowest}}{{end}}',
    ]
    for (const template of refused) expect(renderTemplate(template, 'text/plain', 'digest', now)).toEqual({ error: expect.any(String) })
  })
})

describe('weekly digest', () => {
  it('lets a channel opt in to the digest', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    const row = (await screen.findByText('#infra-alerts')).closest('li')!
    expect(within(row).queryByText('Weekly digest')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Edit #infra-alerts' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    const digest = within(dialog).getByRole('checkbox', { name: 'Weekly digest' })
    expect(digest).not.toBeChecked()
    await user.click(digest)
    expect(within(dialog).getByText(/A summary of the past 7 days, sent once a week/)).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.channels.find((c) => c.id === 2)?.events).toContain('digest'))
    expect(await within(row).findByText('Weekly digest')).toBeInTheDocument()
  })

  it('saves when the digest is sent, and sends it now', async () => {
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const panel = await screen.findByRole('region', { name: 'Weekly digest' })
    expect(within(panel).getByLabelText('Day')).toHaveValue('1')
    expect(within(panel).getByText(/Next digest: .*Not sent yet\./)).toBeInTheDocument()
    await user.selectOptions(within(panel).getByLabelText('Day'), '5')
    await user.selectOptions(within(panel).getByLabelText('Time'), '17')
    const zone = within(panel).getByLabelText('Time zone')
    await user.clear(zone)
    await user.type(zone, 'Europe/Paris')
    await user.click(within(panel).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.settings).toMatchObject({ digest_weekday: 5, digest_hour: 17, digest_timezone: 'Europe/Paris' }))
    expect(await screen.findByText('Digest schedule saved.')).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Send Now' }))
    expect(await screen.findByText('Digest sent to 1 channel.')).toBeInTheDocument()

    db.state.channels = db.state.channels.map((c) => ({ ...c, events: c.events.filter((e) => e !== 'digest') }))
    await user.click(within(panel).getByRole('button', { name: 'Send Now' }))
    expect(await screen.findByText(/No channel receives the weekly digest yet/)).toBeInTheDocument()
  })

  it('names the channels the digest could not reach', async () => {
    server.use(
      http.post('/api/digest/send', () => HttpResponse.json({ sent: 2, failed: [{ id: 1, name: 'Ops team', error: 'delivery failed (HTTP 500)' }] })),
    )
    const user = userEvent.setup()
    renderApp('/settings?tab=server')
    const panel = await screen.findByRole('region', { name: 'Weekly digest' })
    await user.click(within(panel).getByRole('button', { name: 'Send Now' }))
    expect(await screen.findByText('Digest sent to 2 channels. Failed: Ops team (delivery failed (HTTP 500))')).toBeInTheDocument()
  })
})
