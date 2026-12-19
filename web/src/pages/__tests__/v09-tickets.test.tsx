import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { channelTarget, ticketBase } from '../../lib/channels'

async function openNew(user: ReturnType<typeof userEvent.setup>, type: string) {
  renderApp('/notifications')
  await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
  const dialog = await screen.findByRole('dialog', { name: 'New channel' })
  await user.selectOptions(within(dialog).getByLabelText('Type'), type)
  return dialog
}

describe('Ticket channels', () => {
  it('names the tracker a channel points at', () => {
    expect(ticketBase({ type: 'github_issues', config: {} })).toBe('https://api.github.com')
    expect(ticketBase({ type: 'gitlab_issues', config: { url: 'https://gitlab.example.com/' } })).toBe('https://gitlab.example.com')
    const channel = { id: 1, name: 'x', type: 'jira' as const, config: { url: 'https://acme.atlassian.net', project: 'OPS' }, events: [], enabled: true }
    expect(channelTarget(channel)).toBe('OPS · acme.atlassian.net')
  })

  it('creates a GitHub Issues channel', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user, 'github_issues')
    expect(within(dialog).getByText(/opens one issue per incident of a job/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Name'), 'Ops issues')
    await user.type(within(dialog).getByLabelText('Repository'), 'acme/ops')
    const token = within(dialog).getByLabelText('Access token')
    expect(token).toHaveAttribute('type', 'password')
    await user.type(token, 'github_pat_0123456789abcdefghij')
    const api = within(dialog).getByLabelText(/^GitHub API/)
    await user.type(api, 'http://ghe.example.com/api/v3')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Enter an https address.')).toBeInTheDocument()
    await user.clear(api)
    await user.type(within(dialog).getByLabelText(/^Labels/), 'croncrow, ops')
    await user.selectOptions(within(dialog).getByLabelText(/When the incident is resolved/), 'comment')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({
      type: 'github_issues',
      name: 'Ops issues',
      config: { repository: 'acme/ops', token: 'github_pat_0123456789abcdefghij', labels: 'croncrow, ops', on_resolve: 'comment' },
    })
    expect(await screen.findByText('acme/ops · api.github.com')).toBeInTheDocument()
  })

  it('asks Jira Cloud for the account email, and not Jira Server', async () => {
    const user = userEvent.setup()
    const dialog = await openNew(user, 'jira')
    await user.type(within(dialog).getByLabelText('Name'), 'Jira')
    await user.type(within(dialog).getByLabelText('Jira address'), 'https://acme.atlassian.net')
    await user.type(within(dialog).getByLabelText('Access token'), 'ATATT3xFfGF0')
    await user.type(within(dialog).getByLabelText('Project key'), 'OPS')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText('Jira Cloud needs the email of the token’s account.')).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText(/^Account email/), 'bot@example.com')
    await user.selectOptions(within(dialog).getByLabelText(/Jira deployment/), 'server')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)?.config).toEqual({ url: 'https://acme.atlassian.net', deployment: 'server', token: 'ATATT3xFfGF0', project: 'OPS' })
  })

  it('keeps the token for the same URL only', async () => {
    db.state.channels.push({
      id: 71,
      type: 'gitlab_issues',
      name: 'Tracker',
      config: { url: 'https://gitlab.example.com', project: 'acme/ops', token: 'glpat-secret-0123456789' },
      events: ['failure'],
      enabled: true,
    })
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Edit Tracker' }))
    const dialog = await screen.findByRole('dialog', { name: 'Edit channel' })
    expect(within(dialog).getByLabelText('Access token')).toHaveValue('••••')
    expect(dialog.textContent).not.toContain('glpat-secret')
    const url = within(dialog).getByLabelText(/^GitLab address/)
    await user.clear(url)
    await user.type(url, 'https://gitlab.example.com:8443')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/the URL changed \(scheme, host, port or path\)/)).toBeInTheDocument()
    await user.clear(url)
    await user.type(url, 'https://gitlab.example.com')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.find((c) => c.id === 71)?.config.token).toBe('glpat-secret-0123456789')
  })

  it('lists the tickets of an incident with their links', async () => {
    const incident = db.incidents().find((i) => i.status !== 'resolved' && i.kind === 'failure')!
    db.state.channels.push({
      id: 72,
      type: 'jira',
      name: 'Jira ops',
      config: { url: 'https://acme.atlassian.net', project: 'OPS', email: 'bot@example.com', token: 'x' },
      events: ['failure'],
      enabled: true,
    })
    renderApp(`/incidents/${incident.id}`)
    const panel = await screen.findByRole('region', { name: 'Tickets' })
    const link = within(panel).getByRole('link', { name: `OPS-${100 + incident.id}` })
    expect(link).toHaveAttribute('href', `https://acme.atlassian.net/browse/OPS-${100 + incident.id}`)
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    expect(within(panel).getByText('Open')).toBeInTheDocument()
    expect(within(panel).getByText(/Jira ops/)).toBeInTheDocument()
  })

  it('shows no tickets panel without a ticket channel', async () => {
    const incident = db.incidents()[0]!
    renderApp(`/incidents/${incident.id}`)
    await screen.findByRole('region', { name: 'Summary' })
    expect(screen.queryByRole('region', { name: 'Tickets' })).not.toBeInTheDocument()
  })
})
