import { describe, expect, it } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp, renderWithProviders } from '../../test/render'
import { db } from '../../test/server'
import { FreezeBadge } from '../../components/runs/FreezeBadge'
import { bandBox, entryProblem, formatEntrySpan, holidayDays, parseTags, splitEntries } from '../../lib/holidays'
import { readICal, zoned } from '../../mocks/v09calendars'
import type { HolidayEntry } from '../../lib/types'

const ICS = [
  'BEGIN:VCALENDAR',
  'VERSION:2.0',
  'BEGIN:VEVENT',
  'DTSTART;VALUE=DATE:20270714',
  'DTEND;VALUE=DATE:20270715',
  'SUMMARY:Bastille',
  '  Day',
  'END:VEVENT',
  'BEGIN:VEVENT',
  'DTSTART;VALUE=DATE:20270101',
  'RRULE:FREQ=WEEKLY',
  'SUMMARY:Every week',
  'END:VEVENT',
  'END:VCALENDAR',
].join('\r\n')

describe('holiday helpers', () => {
  it('checks entries as the server does', () => {
    expect(entryProblem('holiday', '2026-12-25', '')).toBeNull()
    expect(entryProblem('holiday', '2026-02-30', '')).toBe('dates')
    expect(entryProblem('holiday', '2026-12-26', '2026-12-25')).toBe('order')
    expect(entryProblem('holiday', '2026-01-01', '2027-06-01')).toBe('span')
    expect(entryProblem('holiday', '1969-12-31', '')).toBe('years')
    expect(entryProblem('freeze', '2026-12-20T18:00', '2026-12-20T18:00')).toBe('order')
    expect(entryProblem('freeze', '2026-12-20T18:00', '2026-12-22T08:00')).toBeNull()
    expect(entryProblem('freeze', '2026-12-20', '2026-12-22')).toBe('dates')
  })

  it('formats, sorts and places entries', () => {
    const e = (id: number, kind: HolidayEntry['kind'], start: string, end: string): HolidayEntry => ({ id, calendar_id: 1, kind, label: 'x', start, end, source: 'manual', created_at: '' })
    expect(holidayDays(e(1, 'holiday', '2026-12-24', '2026-12-26'))).toBe(3)
    expect(formatEntrySpan(e(1, 'holiday', '2026-12-25', '2026-12-25'), 'en')).toBe('Dec 25, 2026')
    const { holidays, freezes } = splitEntries([e(2, 'holiday', '2026-12-25', '2026-12-25'), e(3, 'freeze', '2026-12-01T00:00', '2026-12-02T00:00'), e(1, 'holiday', '2026-01-01', '2026-01-01')])
    expect(holidays.map((x) => x.id)).toEqual([1, 2])
    expect(freezes.map((x) => x.id)).toEqual([3])
    expect(bandBox('2026-12-20T00:00:00Z', '2026-12-21T00:00:00Z', { start: '2026-12-19T00:00:00Z', end: '2026-12-20T12:00:00Z' })).toEqual({ left: 0, width: 50 })
    expect(parseTags('Shop, db  db')).toEqual(['shop', 'db'])
  })

  it('reads an iCalendar file in the demo, and a wall time in a zone', () => {
    const read = readICal(ICS, new Date('2026-12-19T00:00:00Z'))
    expect(read).toMatchObject({ events: 2, skipped: 1, skipped_reasons: { recurrence: 1 }, holidays: [{ start: '2027-07-14', end: '2027-07-14', label: 'Bastille Day' }] })
    expect(readICal('hello', new Date())).toBe('not an iCalendar file')
    expect(new Date(zoned('Asia/Tokyo', '2026-12-25')).toISOString()).toBe('2026-12-24T15:00:00.000Z')
  })

  it('flags a run during a freeze', () => {
    renderWithProviders(<FreezeBadge run={{ in_freeze: true }} />)
    expect(screen.getByText('During a freeze')).toBeInTheDocument()
  })
})

describe('holiday calendars', () => {
  it('lists the calendars with what they cover', async () => {
    renderApp('/holidays')
    await screen.findByRole('heading', { level: 1, name: 'Holiday calendars' })
    const france = await screen.findByRole('listitem', { name: 'France' })
    expect(within(france).getByText(/5 holidays · 1 freeze period/)).toBeInTheDocument()
    expect(within(france).getByText('Tags: shop')).toBeInTheDocument()
    expect(within(france).getByText('Freeze alerts on')).toBeInTheDocument()
    const japan = screen.getByRole('listitem', { name: 'Japan office' })
    expect(within(japan).getByText('1 job attached')).toBeInTheDocument()
  })

  it('creates a calendar, refusing an unknown time zone', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/holidays')
    await user.click(await screen.findByRole('button', { name: 'New calendar' }))
    const dialog = await screen.findByRole('dialog', { name: 'New holiday calendar' })
    await user.type(within(dialog).getByLabelText('Name'), 'Germany')
    const zone = within(dialog).getByLabelText('Time zone')
    await user.clear(zone)
    await user.type(zone, 'Mars/Olympus')
    await user.type(within(dialog).getByLabelText(/^Tags/), 'billing, Bad tag!')
    await user.click(within(dialog).getByRole('button', { name: 'Create calendar' }))
    expect(await within(dialog).findByText('Pick a time zone from the list.')).toBeInTheDocument()
    expect(within(dialog).getByText(/is not a tag/)).toBeInTheDocument()
    await user.clear(zone)
    await user.type(zone, 'Europe/Berlin')
    await user.clear(within(dialog).getByLabelText(/^Tags/))
    await user.type(within(dialog).getByLabelText(/^Tags/), 'billing')
    await user.click(within(dialog).getByRole('switch', { name: 'Freeze alerts' }))
    await user.click(within(dialog).getByRole('button', { name: 'Create calendar' }))
    await waitFor(() => expect(db.state.holidayCalendars).toHaveLength(3))
    expect(db.state.holidayCalendars!.at(-1)).toMatchObject({ name: 'Germany', timezone: 'Europe/Berlin', tags: ['billing'], alert_freeze: true, team_id: 1 })
    expect(router.state.location.pathname).toBe('/holidays')
    expect(await screen.findByRole('link', { name: 'Germany' })).toBeInTheDocument()
  })

  it('adds a holiday and a freeze period, then deletes the calendar', async () => {
    const user = userEvent.setup()
    const { router } = renderApp('/holidays/2')
    await screen.findByRole('heading', { level: 1, name: 'Japan office' })
    expect(screen.getByText('Golden Week')).toBeInTheDocument()
    expect(screen.getByText(/3 days/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Add' }))
    const form = screen.getByRole('form', { name: 'Add' })
    await user.click(within(form).getByRole('button', { name: 'Add' }))
    expect(await within(form).findByText('Give it a label.')).toBeInTheDocument()
    await user.type(within(form).getByLabelText('Label'), 'Founding day')
    await user.type(within(form).getByLabelText('First day'), '2027-02-11')
    await user.click(within(form).getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(db.state.holidayCalendars![1]!.entries.some((e) => e.label === 'Founding day' && e.start === '2027-02-11' && e.end === '2027-02-11')).toBe(true))

    await user.click(await screen.findByRole('button', { name: 'Add' }))
    const second = screen.getByRole('form', { name: 'Add' })
    await user.click(within(second).getByRole('radio', { name: 'Freeze period' }))
    await user.type(within(second).getByLabelText('Label'), 'Migration')
    await user.type(within(second).getByLabelText('Starts'), '2027-03-01T20:00')
    await user.type(within(second).getByLabelText('Ends'), '2027-03-01T18:00')
    await user.click(within(second).getByRole('button', { name: 'Add' }))
    expect(await within(second).findByText('The end must come after the start.')).toBeInTheDocument()
    await user.clear(within(second).getByLabelText('Ends'))
    await user.type(within(second).getByLabelText('Ends'), '2027-03-02T06:00')
    await user.click(within(second).getByRole('button', { name: 'Add' }))
    await waitFor(() => expect(db.state.holidayCalendars![1]!.entries.some((e) => e.kind === 'freeze' && e.label === 'Migration')).toBe(true))
    expect(await screen.findByText('Migration')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Delete calendar' }))
    const confirm = await screen.findByRole('alertdialog')
    await user.click(within(confirm).getByRole('button', { name: 'Delete calendar' }))
    await waitFor(() => expect(router.state.location.pathname).toBe('/holidays'))
    expect(db.state.holidayCalendars!.some((c) => c.id === 2)).toBe(false)
  })

  it('previews an iCalendar file, then imports it', async () => {
    const user = userEvent.setup()
    renderApp('/holidays/1')
    await screen.findByRole('heading', { level: 1, name: 'France' })
    const file = new File([ICS], 'france.ics', { type: 'text/calendar' })
    await user.upload(screen.getByLabelText('Choose an .ics file'), file)
    expect(await screen.findByText(/1 holiday to import/)).toBeInTheDocument()
    expect(screen.getByText(/1 event skipped: unsupported recurrence \(1\)/)).toBeInTheDocument()
    expect(screen.getByRole('table', { name: 'Holidays in the file' })).toHaveTextContent('Bastille Day')
    const before = db.state.holidayCalendars![0]!.entries.length
    await user.click(screen.getByRole('button', { name: 'Import 1 holiday' }))
    await waitFor(() => expect(db.state.holidayCalendars![0]!.entries).toHaveLength(before + 1))
    expect(db.state.holidayCalendars![0]!.entries.at(-1)).toMatchObject({ start: '2027-07-14', label: 'Bastille Day', source: 'ical' })
  })

  it('lets viewers read a calendar but not change it', async () => {
    db.state.role = 'viewer'
    renderApp('/holidays/1')
    await screen.findByRole('heading', { level: 1, name: 'France' })
    expect(screen.queryByRole('button', { name: 'Edit calendar' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Add' })).not.toBeInTheDocument()
    expect(screen.queryByText('Import an iCalendar file')).not.toBeInTheDocument()
  })

  it('shows the covering calendars on a job page, toggles skipping and attaches', async () => {
    const user = userEvent.setup()
    renderApp('/jobs/2')
    const panel = await screen.findByRole('region', { name: 'Holidays' })
    expect(await within(panel).findByRole('link', { name: 'France' })).toBeInTheDocument()
    expect(within(panel).getByText(/Through the tags shop/)).toBeInTheDocument()
    const skip = within(panel).getByRole('switch', { name: 'Does not run on public holidays' })
    expect(skip).toBeChecked()
    await user.click(skip)
    await waitFor(() => expect(db.state.jobPatches[2]?.skip_holidays).toBe(false))
    await user.selectOptions(within(panel).getByLabelText('Attach to a calendar…'), within(panel).getByRole('option', { name: 'Japan office' }))
    await user.click(within(panel).getByRole('button', { name: 'Attach' }))
    await waitFor(() => expect(db.state.holidayCalendars![1]!.jobs).toContain(2))
    await user.click(await within(panel).findByRole('button', { name: 'Detach from Japan office' }))
    await waitFor(() => expect(db.state.holidayCalendars![1]!.jobs).not.toContain(2))
  })

  it('shows holidays and skipped starts on the calendar', async () => {
    const user = userEvent.setup()
    renderApp('/calendar')
    await screen.findByRole('region', { name: 'web-1' })
    await user.click(screen.getByRole('radio', { name: 'Next 7 days' }))
    const bands = await screen.findByRole('region', { name: 'Holidays and freeze periods' })
    expect(within(bands).getByText('Company day off')).toBeInTheDocument()
    expect(within(bands).getByText('End of year release freeze')).toBeInTheDocument()
    const web = await screen.findByRole('region', { name: 'web-1' })
    expect(within(web).getByText(/skipped on (a )?holidays?/)).toBeInTheDocument()
  })
})
