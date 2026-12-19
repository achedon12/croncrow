import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'

describe('agent update', () => {
  it('lets an admin update an outdated agent and shows its progress', async () => {
    const user = userEvent.setup()
    renderApp('/hosts/3')
    const panel = await screen.findByRole('region', { name: 'Agent update' })
    expect(within(panel).getByText(/checks its checksum and its signed build provenance/)).toBeInTheDocument()
    await user.click(within(panel).getByRole('button', { name: 'Update agent to 0.2.0' }))
    const state = await within(panel).findByTestId('agent-update-state')
    expect(within(state).getByText('Waiting for the agent')).toBeInTheDocument()
    expect(within(state).getByText('to 0.2.0')).toBeInTheDocument()
    expect(within(state).getByText(/Requested by admin@example.com/)).toBeInTheDocument()
    expect(within(panel).queryByRole('button', { name: /Update agent/ })).not.toBeInTheDocument()
  })

  it('shows a failure with the agent’s message', async () => {
    server.use(
      http.get('/api/hosts/:id/agent-update', () =>
        HttpResponse.json({
          self_update: true, agent_version: '0.1.0', target_version: '0.2.0', can_update: true,
          update: { version: '0.2.0', state: 'failed', message: 'the binary belongs to the croncrow-agent package', requested_at: new Date().toISOString(), requested_by: 'admin@example.com', changed_at: null },
        }),
      ),
    )
    renderApp('/hosts/3')
    const panel = await screen.findByRole('region', { name: 'Agent update' })
    expect(await within(panel).findByText('Failed')).toBeInTheDocument()
    expect(within(panel).getByText('the binary belongs to the croncrow-agent package')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'Update agent to 0.2.0' })).toBeInTheDocument()
  })

  it('explains how to turn it on when the agent does not allow it', async () => {
    server.use(
      http.get('/api/hosts/:id/agent-update', () =>
        HttpResponse.json({ self_update: false, agent_version: '0.1.0', target_version: '0.2.0', can_update: false, reason: 'disabled', update: null }),
      ),
    )
    renderApp('/hosts/3')
    const panel = await screen.findByRole('region', { name: 'Agent update' })
    expect(within(panel).getByText(/set self_update: true in its agent.yml/)).toBeInTheDocument()
    expect(within(panel).queryByRole('button')).not.toBeInTheDocument()
  })

  it('shows the refusal of the server', async () => {
    const user = userEvent.setup()
    server.use(http.post('/api/hosts/:id/agent-update', () => HttpResponse.json({ error: 'the host is offline' }, { status: 409 })))
    renderApp('/hosts/3')
    const panel = await screen.findByRole('region', { name: 'Agent update' })
    await user.click(within(panel).getByRole('button', { name: 'Update agent to 0.2.0' }))
    expect(await within(panel).findByText(/the host is offline/)).toBeInTheDocument()
  })

  it('is not offered to viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/hosts/3')
    const panel = await screen.findByRole('region', { name: 'Agent update' })
    expect(within(panel).queryByRole('button')).not.toBeInTheDocument()
  })

  it('says nothing for an up-to-date agent', async () => {
    renderApp('/hosts/1')
    expect(await screen.findByRole('heading', { level: 1, name: 'web-1' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Agent update' })).not.toBeInTheDocument()
  })
})

describe('Windows hosts', () => {
  it('lists the Task Scheduler’s tasks with their type and disabled state', async () => {
    renderApp('/hosts/7')
    expect(await screen.findByRole('heading', { level: 1, name: 'win-app-1' })).toBeInTheDocument()
    expect(screen.getAllByText('Windows Server 2022 Standard 21H2').length).toBeGreaterThan(0)
    expect(await screen.findAllByText('Nightly database')).not.toHaveLength(0)
    expect(screen.getAllByText('Disabled').length).toBeGreaterThan(0)
  })

  it('explains a disabled task', async () => {
    renderApp('/jobs/33')
    expect(await screen.findByRole('heading', { level: 1, name: 'Weekly sales' })).toBeInTheDocument()
    expect(screen.getByText(/disabled in the Windows Task Scheduler/)).toBeInTheDocument()
    expect(screen.getByText('None while the task is disabled.')).toBeInTheDocument()
    expect(screen.getAllByText('Windows task').length).toBeGreaterThan(0)
  })
})

describe('macOS and FreeBSD hosts', () => {
  it('lists a Mac’s launchd jobs with their type and disabled state', async () => {
    renderApp('/hosts/8')
    expect(await screen.findByRole('heading', { level: 1, name: 'mac-mini' })).toBeInTheDocument()
    expect(screen.getAllByText('macOS 15.2').length).toBeGreaterThan(0)
    expect(await screen.findAllByText('com.example.restic')).not.toHaveLength(0)
    expect(screen.getAllByText('launchd job').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Disabled').length).toBeGreaterThan(0)
  })

  it('explains a disabled launchd job, with its property list', async () => {
    renderApp('/jobs/37')
    expect(await screen.findByRole('heading', { level: 1, name: 'com.example.report' })).toBeInTheDocument()
    expect(screen.getByText(/disabled in launchd/)).toBeInTheDocument()
    expect(screen.getByText('None while the job is disabled.')).toBeInTheDocument()
    expect(screen.getByText('Property list')).toBeInTheDocument()
    expect(screen.getByText(/the agent never changes them/)).toBeInTheDocument()
  })

  it('shows the crontabs of a FreeBSD host', async () => {
    renderApp('/hosts/9')
    expect(await screen.findByRole('heading', { level: 1, name: 'nas-1' })).toBeInTheDocument()
    expect(screen.getAllByText('FreeBSD 14.2-RELEASE').length).toBeGreaterThan(0)
    expect(await screen.findAllByText('periodic daily')).not.toHaveLength(0)
  })
})
