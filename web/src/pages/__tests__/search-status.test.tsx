import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw'
import { renderApp } from '../../test/render'
import { db, server } from '../../test/server'

describe('search', () => {
  it('finds tags in the palette and opens the output search', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/')
    await screen.findByRole('heading', { level: 1, name: 'Overview' })
    await user.keyboard('{Control>}k{/Control}')
    const dialog = await screen.findByRole('dialog', { name: 'Command palette' })
    await user.type(within(dialog).getByRole('combobox'), 'shop')
    expect(await within(dialog).findByRole('option', { name: /^shop/ }, { timeout: 3000 })).toBeInTheDocument()
    await user.click(within(dialog).getByRole('option', { name: /Search “shop” in run output/ }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/search'))
    expect(router.state.location.search).toBe('?q=shop&scope=output')
    expect(await screen.findByRole('heading', { level: 1, name: 'Search' })).toBeInTheDocument()
  })

  it('highlights the matched words of the output as text', async () => {
    renderApp('/search?q=Forbidden&scope=output')
    const section = await screen.findByRole('region', { name: 'Run output' })
    const marks = section.querySelectorAll('mark')
    expect(marks.length).toBeGreaterThan(0)
    expect(marks[0]).toHaveTextContent('Forbidden')
    expect(within(section).getAllByRole('link', { name: 'sitemap-generate.sh' })[0]).toHaveAttribute('href', expect.stringMatching(/^\/jobs\/2\?run=\d+$/))
  })

  it('never renders a snippet as HTML', async () => {
    server.use(
      http.get('/api/search', () =>
        HttpResponse.json({
          query: 'x',
          jobs: [],
          hosts: [],
          tags: [],
          runs: [{ run_id: 1, job: { id: 2, host_id: 1, hostname: 'web-1', label: 'evil', type: 'cron' }, started_at: new Date().toISOString(), status: 'success', snippet: '<img src=x onerror="alert(1)"> \u0002bold\u0003 <b>no</b>' }],
        }),
      ),
    )
    renderApp('/search?q=x&scope=output')
    const section = await screen.findByRole('region', { name: 'Run output' })
    expect(section.querySelector('img')).toBeNull()
    expect(section.querySelector('b')).toBeNull()
    expect(section.querySelector('mark')).toHaveTextContent('bold')
    expect(within(section).getByText(/<img src=x onerror="alert\(1\)">/)).toBeInTheDocument()
  })

  it('switches scopes and shows the rate limit', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/search?q=db')
    expect(await screen.findByRole('region', { name: 'Hosts' })).toHaveTextContent('db-1')
    await user.click(screen.getByRole('radio', { name: 'Tags' }))
    expect(router.state.location.search).toBe('?q=db&scope=tags')
    expect(await screen.findByRole('link', { name: 'db' })).toHaveAttribute('href', '/jobs?tag=db')

    server.use(http.get('/api/search', () => HttpResponse.json({ error: 'too many searches' }, { status: 429, headers: { 'Retry-After': '3' } })))
    await user.click(screen.getByRole('radio', { name: 'Output' }))
    expect(await screen.findByText('Too many output searches in a row. Try again in 3 s.')).toBeInTheDocument()
  })
})

describe('status pages', () => {
  it('lists pages with their public address', async () => {
    renderApp('/status-pages')
    const url = await screen.findByTestId('status-page-url')
    expect(url).toHaveTextContent('https://croncrow.example.com/status/k3V9tqXo2LbR8wNc5yZf1A')
    expect(screen.getByRole('link', { name: 'Open Acme shop in a new tab' })).toHaveAttribute('href', 'https://croncrow.example.com/status/k3V9tqXo2LbR8wNc5yZf1A')
    expect(screen.getByText('Nightly database backup')).toBeInTheDocument()
  })

  it('creates, rotates and deletes a page', async () => {
    const user = userEvent.setup()
    renderApp('/status-pages')
    await user.click(await screen.findByRole('button', { name: 'Add Status Page' }))
    const dialog = await screen.findByRole('dialog', { name: 'New status page' })
    expect(within(dialog).getByText(/The label is all the public sees/)).toBeInTheDocument()
    await user.type(within(dialog).getByLabelText('Title'), 'Backups')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText('Add at least one item.')).toBeInTheDocument()

    await user.click(within(dialog).getByRole('button', { name: 'Add Item' }))
    const first = within(dialog).getByRole('group', { name: 'Item 1' })
    await user.selectOptions(within(first).getByLabelText('Job'), '10')
    await user.type(within(first).getByLabelText(/Public label/), 'Database backup')
    await user.click(within(dialog).getByRole('button', { name: 'Add Item' }))
    const second = within(dialog).getByRole('group', { name: 'Item 2' })
    await user.selectOptions(within(second).getByLabelText('Show'), 'tag')
    await user.type(within(second).getByLabelText('Tag'), 'backups')
    await user.type(within(second).getByLabelText(/Public label/), 'All backups')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(db.state.statusPages).toHaveLength(2))
    expect(db.state.statusPages[1]).toMatchObject({
      title: 'Backups',
      items: [
        { kind: 'job', job_id: 10, tag: '', label: 'Database backup' },
        { kind: 'tag', job_id: null, tag: 'backups', label: 'All backups' },
      ],
    })

    const old = db.state.statusPages[0]!.public_id
    await user.click(await screen.findByRole('button', { name: 'Change the address of Acme shop' }))
    const rotate = await screen.findByRole('alertdialog', { name: 'Change the address of Acme shop?' })
    expect(within(rotate).getByText(/the old link stops working at once/)).toBeInTheDocument()
    await user.click(within(rotate).getByRole('button', { name: 'Change Address' }))
    await waitFor(() => expect(db.state.statusPages[0]!.public_id).not.toBe(old))

    await user.click(screen.getByRole('button', { name: 'Delete Backups' }))
    const confirm = await screen.findByRole('alertdialog', { name: 'Delete Backups?' })
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(db.state.statusPages).toHaveLength(1))
  })

  it('is read-only for viewers', async () => {
    db.state.role = 'viewer'
    renderApp('/status-pages')
    expect(await screen.findByTestId('status-page-url')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add Status Page' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Change the address/ })).not.toBeInTheDocument()
  })
})
