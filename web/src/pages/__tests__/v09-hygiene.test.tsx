import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { explanationKey, hygieneVars, monthName, suggestionKey } from '../../lib/hygiene'
import type { HygieneFinding } from '../../lib/types'

const finding = (over: Partial<HygieneFinding>): HygieneFinding => ({
  job_id: 1,
  job_label: 'x',
  host_id: 1,
  hostname: 'web-1',
  team_id: 1,
  type: 'cron',
  source: '/etc/crontab',
  line: 1,
  user: 'root',
  schedule: '* * * * *',
  command: 'x',
  full_tracking: false,
  check: 'percent',
  severity: 'error',
  code: 'percent',
  params: {},
  ignored: null,
  ...over,
})

describe('crontab hygiene wording', () => {
  it('picks the sentences and fills them', () => {
    const fmt = { duration: (ms: number) => `${ms / 1000}s`, month: (m: number) => monthName('en', m) }
    const overlap = finding({ check: 'overlap', code: 'overlap', params: { median_seconds: 420, interval_seconds: 300, lock: '/tmp/l' } })
    expect(hygieneVars(overlap, fmt)).toMatchObject({ median: '420s', interval: '300s', lock: '/tmp/l' })
    const months = finding({ check: 'schedule', code: 'date_skips_months', params: { months: [2, 4] } })
    expect(hygieneVars(months, fmt).months).toBe('February, April')
    expect(suggestionKey(months)).toBe('hygiene.suggest.lastDay')
    expect(hygieneVars(finding({ params: { programs: ['nginx', 'service'], bashism: true } }), fmt)).toEqual({ programs: 'nginx, service' })
    expect(suggestionKey(finding({ check: 'root_user', code: 'home', params: { system: true } }))).toBe('hygiene.suggest.rootSystem')
    expect(suggestionKey(finding({ check: 'root_user', code: 'home', params: { anacron: true } }))).toBe('hygiene.suggest.rootAnacron')
    expect(suggestionKey(finding({ check: 'output_discarded', code: 'devnull', params: { trackable: true } }))).toBe('hygiene.suggest.devnullTrack')
    expect(suggestionKey(finding({ check: 'same_minute', code: 'same_minute', params: { minute: 7 } }))).toBe('hygiene.suggest.sameMinuteAt')
    expect(explanationKey(finding({ check: 'schedule', code: 'something_new' }))).toBe('hygiene.check.schedule')
  })
})

describe('crontab hygiene page', () => {
  it('lists the problems by check with their fixed line, and ignores one', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/hygiene')
    const percent = await screen.findByRole('article', { name: 'Unescaped %: mysqldump' })
    expect(within(percent).getByText(/it runs “mysqldump --all-databases \| gzip > \/srv\/dumps\/all-\$\(date \+”/)).toBeInTheDocument()
    expect(within(percent).getByText('30 2 * * * root mysqldump --all-databases | gzip > /srv/dumps/all-$(date +\\%F).sql.gz')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Errors thrown away' })).toBeInTheDocument()
    const path = screen.getByRole('article', { name: 'Program out of cron’s PATH: logrotate' })
    expect(within(path).getByText(/logrotate usually lives in \/usr\/sbin/)).toBeInTheDocument()
    expect(within(path).getByText('PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin')).toBeInTheDocument()
    const root = screen.getByRole('article', { name: 'Root job that may not need root: sync.sh' })
    expect(within(root).getByText(/only works in alice’s home directory/)).toBeInTheDocument()
    expect(within(root).getByText(/crontab -u alice -e/)).toBeInTheDocument()
    expect(screen.getByRole('article', { name: 'Schedule that never runs: month-end-report' })).toBeInTheDocument()
    // Old agents: the PATH check is skipped, and said so.
    expect(screen.getByText(/The PATH check skipped \d+ lines/)).toBeInTheDocument()
    // A fully tracked line is not reported for its output.
    expect(screen.getAllByRole('article', { name: 'Errors thrown away: artisan schedule:run' })).toHaveLength(1)

    await user.click(within(percent).getByRole('button', { name: 'Ignore' }))
    const dialog = await screen.findByRole('dialog', { name: 'Ignore this check for this job' })
    await user.type(within(dialog).getByLabelText(/Why/), 'x'.repeat(501))
    expect(within(dialog).getByText('At most 500 characters.')).toBeInTheDocument()
    await user.clear(within(dialog).getByLabelText(/Why/))
    await user.type(within(dialog).getByLabelText(/Why/), 'The dump name is set by the script')
    await user.click(within(dialog).getByRole('button', { name: 'Ignore' }))
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Unescaped %: mysqldump' })).not.toBeInTheDocument())
    expect(db.state.hygieneIgnores?.[43]?.percent?.note).toBe('The dump name is set by the script')
    expect(db.state.audit[0]).toMatchObject({ action: 'job.hygiene_ignore', target_id: 43 })

    await user.click(screen.getByRole('switch', { name: /Show ignored checks/ }))
    const ignored = await screen.findByRole('article', { name: 'Unescaped %: mysqldump' })
    expect(within(ignored).getByText('The dump name is set by the script')).toBeInTheDocument()
    await user.click(within(ignored).getByRole('button', { name: 'Check again' }))
    await waitFor(() => expect(db.state.hygieneIgnores?.[43]?.percent).toBeUndefined())
    expect(db.state.audit[0]).toMatchObject({ action: 'job.hygiene_unignore', target_id: 43 })
  })

  it('filters by check and by host', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/hygiene?check=path')
    expect(await screen.findByRole('article', { name: 'Program out of cron’s PATH: logrotate' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Unescaped %' })).not.toBeInTheDocument()
    await user.selectOptions(screen.getByLabelText('Check'), '')
    await user.selectOptions(await screen.findByLabelText('Host'), screen.getByRole('option', { name: /^docker-1/ }))
    expect(await screen.findByRole('article', { name: 'Errors thrown away: artisan schedule:run' })).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('article', { name: 'Unescaped %: mysqldump' })).not.toBeInTheDocument())
  })

  it('shows a job’s findings in its page', async () => {
    renderApp('/jobs/44')
    const panel = await screen.findByRole('region', { name: 'Crontab hygiene' })
    expect(await within(panel).findByRole('article', { name: 'Errors thrown away' })).toBeInTheDocument()
    expect(within(panel).getByRole('article', { name: 'Program out of cron’s PATH' })).toBeInTheDocument()
    expect(within(panel).getAllByRole('button', { name: 'Ignore' })).toHaveLength(2)
  })

  it('hides the ignore buttons from a viewer', async () => {
    db.state.role = 'viewer'
    renderApp('/jobs/hygiene')
    expect(await screen.findByRole('article', { name: 'Unescaped %: mysqldump' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Ignore' })).not.toBeInTheDocument()
  })

  it('says when a line is clean', async () => {
    renderApp('/jobs/10')
    const panel = await screen.findByRole('region', { name: 'Crontab hygiene' })
    expect(await within(panel).findByText('No problem found in this line.')).toBeInTheDocument()
    expect(within(panel).getByText('The PATH check was skipped: this host’s agent is older than 0.9.0.')).toBeInTheDocument()
  })
})
