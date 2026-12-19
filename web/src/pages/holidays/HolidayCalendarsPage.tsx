import { useState } from 'react'
import { Link } from 'react-router'
import { BellRing, CalendarOff, Plus } from 'lucide-react'
import { useHolidayCalendars } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useCanAny, useSessionTeams } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { HolidayCalendar } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { HolidayCalendarDialog } from '../../components/holidays/HolidayCalendarDialog'

function Row({ calendar, teamName }: { calendar: HolidayCalendar; teamName?: string }) {
  const { t, tn } = useI18n()
  return (
    <li className="grid gap-2 px-4 py-3.5 sm:px-5 md:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_auto] md:items-center" aria-label={calendar.name}>
      <div className="min-w-0">
        <Link to={`/holidays/${calendar.id}`} className="block truncate font-medium text-fg hover:underline">
          {calendar.name}
        </Link>
        <p className="mt-0.5 truncate text-xs text-fg-3">
          <span translate="no">{calendar.timezone}</span>
          {teamName ? ` · ${teamName}` : ''}
        </p>
      </div>
      <p className="min-w-0 text-13 text-fg-2">
        {tn('holidays.holidayCount', calendar.holidays)} · {tn('holidays.freezeCount', calendar.freezes)}
        <span className="block truncate text-xs text-fg-3">
          {calendar.tags.length ? t('holidays.coversTags', { tags: calendar.tags.join(', ') }) : null}
          {calendar.tags.length && calendar.jobs.length ? ' · ' : null}
          {calendar.jobs.length ? tn('holidays.jobCount', calendar.jobs.length) : null}
          {!calendar.tags.length && !calendar.jobs.length ? t('holidays.coversNothing') : null}
        </span>
      </p>
      <div className="flex flex-wrap gap-1.5">
        {calendar.alert_freeze ? (
          <Badge tone="info" icon={BellRing}>
            {t('holidays.alertsOn')}
          </Badge>
        ) : null}
      </div>
    </li>
  )
}

/** Holiday calendars: public holidays and freeze periods of the teams, and what they cover. */
export function HolidayCalendarsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('holidays.title'))
  const calendars = useHolidayCalendars()
  const canAdd = useCanAny('editor')
  const teams = useSessionTeams()
  const [creating, setCreating] = useState<number | null>(null)
  const all = calendars.data ?? []
  const teamName = (id: number) => (teams.length > 1 ? teams.find((x) => x.id === id)?.name : undefined)
  const add = canAdd ? (
    <Button variant="primary" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setCreating(Date.now())}>
      {t('holidays.new')}
    </Button>
  ) : null
  return (
    <>
      <PageHeader title={t('holidays.title')} lead={all.length ? tn('holidays.count', all.length) : t('holidays.lead')} actions={all.length ? add : undefined} />
      {calendars.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        </Card>
      ) : calendars.isError ? (
        <Card>
          <ErrorState error={calendars.error} onRetry={() => calendars.refetch()} />
        </Card>
      ) : all.length === 0 ? (
        <Card>
          <EmptyState icon={CalendarOff} title={t('holidays.emptyTitle')} body={t('holidays.emptyBody')} action={add} />
        </Card>
      ) : (
        <Panel id="holiday-calendars" title={t('holidays.title')} icon={<CalendarOff className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
          <ul className="divide-y divide-border">
            {all.map((c) => (
              <Row key={c.id} calendar={c} teamName={teamName(c.team_id)} />
            ))}
          </ul>
        </Panel>
      )}
      {creating !== null ? <HolidayCalendarDialog key={creating} onClose={() => setCreating(null)} /> : null}
    </>
  )
}
