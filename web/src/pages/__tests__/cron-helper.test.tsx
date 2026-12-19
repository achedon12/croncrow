import { describe, expect, it } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'

const page = (expr: string, tz = 'Europe/Paris') => `/tools/cron?${new URLSearchParams({ expr, tz })}`

describe('cron helper page', () => {
  it('explains an expression: words, fields, next runs and daylight saving', async () => {
    renderApp(page('30 2 * * *'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Cron helper' })).toBeInTheDocument()
    const meaning = await screen.findByRole('region', { name: 'Meaning' })
    expect(meaning).toHaveTextContent('Every day at 02:30')
    expect(meaning).toHaveTextContent('Classic cron')

    const fields = screen.getByRole('region', { name: 'Field by field' })
    expect(within(fields).getByRole('row', { name: /Minute 30 At minute 30/ })).toBeInTheDocument()
    expect(within(fields).getByRole('row', { name: /Hour 2 In hour 2/ })).toBeInTheDocument()

    const runs = screen.getByRole('region', { name: 'Next runs' })
    expect(within(runs).getAllByRole('listitem')).toHaveLength(10)
    expect(runs).toHaveTextContent('In Europe/Paris')

    const dst = screen.getByRole('region', { name: 'Daylight saving time' })
    expect(dst).toHaveTextContent(/the clocks in Europe\/Paris go forward from 02:00 to 03:00 \(UTC\+01:00 to UTC\+02:00\)/)
    expect(dst).toHaveTextContent('That day, 1 run doesn’t happen, as its time doesn’t exist: 02:30.')
    // Go picks the second 02:30 when the clocks go back: the run happens once.
    expect(dst).toHaveTextContent('1 run in that stretch happens only once: 02:30 (UTC+01:00).')
    // The daylight-saving notes replace the two hints about it.
    expect(screen.queryByRole('region', { name: 'Worth knowing about this schedule' })).not.toBeInTheDocument()
  })

  it('follows what is typed, and keeps it in the address', async () => {
    const user = userEvent.setup()
    const { router } = renderApp(page('30 2 * * *', 'UTC'))
    const input = await screen.findByLabelText('Cron expression')
    await user.clear(input)
    await user.type(input, '*/15 9-17 * * 1-5')
    const fields = screen.getByRole('region', { name: 'Field by field' })
    expect(await within(fields).findByText('Every 15 minutes (0, 15, 30, and 45)', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(within(fields).getByText('In hour 9–17')).toBeInTheDocument()
    expect(within(fields).getByText('On Monday–Friday')).toBeInTheDocument()
    expect(new URLSearchParams(router.state.location.search).get('expr')).toBe('*/15 9-17 * * 1-5')
    expect(screen.getByRole('region', { name: 'Daylight saving time' })).toHaveTextContent('No daylight-saving change in UTC touches these runs')

    await user.clear(input)
    await user.type(input, '0 61 * * *')
    expect(await screen.findByRole('alert', {}, { timeout: 3000 })).toHaveTextContent(
      'Hour: 61 is out of range. Values go from 0 to 23, and a range can’t end before it starts.',
    )
    expect(screen.queryByRole('region', { name: 'Next runs' })).not.toBeInTheDocument()

    await user.clear(input)
    await user.type(input, '*/10 * * * * ?')
    expect(await screen.findByText('go-cron only', {}, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.getByText(/crontabs don’t accept it/)).toBeInTheDocument()
    expect(screen.getByText(/The builder edits five-field expressions/)).toBeInTheDocument()
  })

  it('builds an expression from presets and field controls', async () => {
    const user = userEvent.setup()
    renderApp(page('30 2 * * *', 'UTC'))
    const input = await screen.findByLabelText('Cron expression')
    const builder = await screen.findByRole('region', { name: 'Builder' })

    await user.click(within(builder).getByRole('button', { name: 'Daily at midnight' }))
    expect(input).toHaveValue('@daily')
    expect(await screen.findByText('the same as 0 0 * * *', {}, { timeout: 3000 })).toBeInTheDocument()

    await user.selectOptions(within(builder).getByLabelText('Hour: how to set it'), 'step')
    expect(input).toHaveValue('0 */2 * * *')
    const step = within(builder).getByLabelText('Hour step')
    await user.clear(step)
    await user.type(step, '6')
    expect(input).toHaveValue('0 */6 * * *')
    // A half-typed value keeps its control.
    await user.clear(step)
    expect(input).toHaveValue('0 */ * * *')
    expect(within(builder).getByLabelText('Hour step')).toBeInTheDocument()
    await user.type(step, '4')

    await user.selectOptions(within(builder).getByLabelText('Day of week: how to set it'), 'between')
    await user.clear(within(builder).getByLabelText('Day of week to'))
    await user.type(within(builder).getByLabelText('Day of week to'), '5')
    await user.clear(within(builder).getByLabelText('Day of week from'))
    await user.type(within(builder).getByLabelText('Day of week from'), '1')
    expect(input).toHaveValue('0 */4 * * 1-5')

    await user.selectOptions(within(builder).getByLabelText('Day of the week'), '3')
    await user.clear(within(builder).getByLabelText('Time'))
    await user.type(within(builder).getByLabelText('Time'), '07:45')
    await user.click(within(builder).getByRole('button', { name: 'Use' }))
    expect(input).toHaveValue('45 7 * * 3')

    await user.click(within(builder).getByRole('button', { name: '@reboot (no calendar)' }))
    expect(await screen.findByText(/@reboot runs when the machine starts: there is no calendar/, {}, { timeout: 3000 })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Next runs' })).not.toBeInTheDocument()
  })

  it('is in the navigation, under Tools', async () => {
    renderApp('/')
    const sidebar = await screen.findByRole('complementary', { name: 'Sidebar' })
    expect(within(sidebar).getByText('Tools')).toBeInTheDocument()
    expect(within(sidebar).getByRole('link', { name: 'Cron helper' })).toHaveAttribute('href', '/tools/cron')
  })

  it('speaks the interface language', async () => {
    renderApp(page('30 2 * * *'), { locale: 'fr' })
    expect(await screen.findByRole('heading', { level: 1, name: 'Assistant cron' })).toBeInTheDocument()
    const dst = await screen.findByRole('region', { name: 'Heure d’été' })
    expect(dst).toHaveTextContent(/les horloges de Europe\/Paris avancent de 02:00 à 03:00/)
  })
})

describe('cron helper on a job', () => {
  it('opens on the job’s expression and time zone, read-only, with a link to the page', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/2')
    const schedule = await screen.findByRole('region', { name: 'Schedule' })
    await user.click(within(schedule).getByRole('button', { name: 'Explain' }))
    const dialog = await screen.findByRole('dialog', { name: 'This schedule, explained' })
    expect(within(dialog).queryByLabelText('Cron expression')).not.toBeInTheDocument()
    expect(within(dialog).getByLabelText('Time zone')).toHaveValue('Europe/Paris')
    expect(await within(dialog).findByText(/go forward from 02:00 to 03:00/)).toBeInTheDocument()
    expect(within(dialog).queryByRole('region', { name: 'Builder' })).not.toBeInTheDocument()
    const link = within(dialog).getByRole('link', { name: 'Open in the cron helper' })
    expect(link).toHaveAttribute('href', `/tools/cron?${new URLSearchParams({ expr: '30 2 * * *', tz: 'Europe/Paris' })}`)

    await user.clear(within(dialog).getByLabelText('Time zone'))
    await user.type(within(dialog).getByLabelText('Time zone'), 'UTC')
    expect(await within(dialog).findByText(/No daylight-saving change in UTC/, {}, { timeout: 3000 })).toBeInTheDocument()
  })

  it('is offered for cron schedules only', async () => {
    const { unmount } = renderApp('/jobs/5')
    const timer = await screen.findByRole('region', { name: 'Schedule' })
    expect(within(timer).queryByRole('button', { name: 'Explain' })).not.toBeInTheDocument()
    unmount()
    renderApp('/jobs/29')
    const ofelia = await screen.findByRole('region', { name: 'Schedule' })
    expect(within(ofelia).getByRole('button', { name: 'Explain' })).toBeInTheDocument()
  })
})
