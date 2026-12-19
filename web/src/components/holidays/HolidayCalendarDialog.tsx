import { useMemo, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarOff } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { isValidTag } from '../../lib/filters'
import { HOLIDAY_LIMITS, parseTags, timeZones } from '../../lib/holidays'
import { useIsAdmin, useTeamsWith } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { HolidayCalendar, HolidayCalendarInput } from '../../lib/types'
import { Dialog } from '../ui/Dialog'
import { Button } from '../ui/Button'
import { Field, Input, Switch, control } from '../ui/Form'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'
import { TeamPicker } from '../teams/TeamPicker'

/** Creates a holiday calendar (calendar undefined) or changes one. */
export function HolidayCalendarDialog({ calendar, onClose, onSaved }: { calendar?: HolidayCalendar; onClose: () => void; onSaved?: (c: HolidayCalendar) => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const editorTeams = useTeamsWith('editor')
  const zones = useMemo(() => timeZones(), [])
  const [name, setName] = useState(calendar?.name ?? '')
  const [description, setDescription] = useState(calendar?.description ?? '')
  const [timezone, setTimezone] = useState(calendar?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone ?? 'UTC')
  const [tags, setTags] = useState((calendar?.tags ?? []).join(', '))
  const [alertFreeze, setAlertFreeze] = useState(calendar?.alert_freeze ?? false)
  const [team, setTeam] = useState<number | undefined>(calendar?.team_id)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const save = useMutation({
    mutationFn: (body: HolidayCalendarInput) => (calendar ? api.updateHolidayCalendar(calendar.id, body) : api.createHolidayCalendar(body)),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(calendar ? t('holidays.saved') : t('holidays.created'), 'success')
      onSaved?.(saved)
      onClose()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const list = parseTags(tags)
    if (!name.trim()) found.name = t('channels.required')
    else if ([...name.trim()].length > HOLIDAY_LIMITS.nameMax) found.name = t('slo.tooLong', { max: HOLIDAY_LIMITS.nameMax })
    if ([...description.trim()].length > HOLIDAY_LIMITS.descriptionMax) found.description = t('slo.tooLong', { max: HOLIDAY_LIMITS.descriptionMax })
    if (!zones.includes(timezone.trim()) && timezone.trim() !== 'UTC') found.timezone = t('holidays.badZone')
    const bad = list.find((x) => !isValidTag(x))
    if (bad) found.tags = t('holidays.badTag', { tag: bad })
    else if (list.length > HOLIDAY_LIMITS.tagsMax) found.tags = t('holidays.tooManyTags', { max: HOLIDAY_LIMITS.tagsMax })
    setErrors(found)
    if (Object.keys(found).length) return
    const body: HolidayCalendarInput = { name: name.trim(), description: description.trim(), timezone: timezone.trim(), tags: list, alert_freeze: alertFreeze }
    if (team !== undefined) body.team_id = team
    save.mutate(body)
  }
  const singleTeam = editorTeams.length === 1 ? editorTeams[0] : undefined
  return (
    <Dialog
      open
      onClose={onClose}
      size="lg"
      title={calendar ? t('holidays.edit') : t('holidays.newTitle')}
      description={t('holidays.dialogLead')}
      icon={<CalendarOff className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="holiday-calendar-form" variant="primary" loading={save.isPending}>
            {calendar ? t('common.save') : t('holidays.create')}
          </Button>
        </>
      }
    >
      <form id="holiday-calendar-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('holidays.name')} error={errors.name}>
          <Input name="name" value={name} maxLength={HOLIDAY_LIMITS.nameMax} onChange={(event) => setName(event.target.value)} />
        </Field>
        <Field label={t('holidays.description')} optional={t('common.optional')} error={errors.description}>
          <textarea
            name="description"
            rows={2}
            maxLength={HOLIDAY_LIMITS.descriptionMax}
            className={cn(control, 'min-h-16 py-2')}
            value={description}
            onChange={(event) => setDescription(event.target.value)}
          />
        </Field>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('holidays.timezone')} help={t('holidays.timezoneHelp')} error={errors.timezone}>
            <Input name="timezone" list="holiday-zones" value={timezone} autoComplete="off" spellCheck={false} onChange={(event) => setTimezone(event.target.value)} />
          </Field>
          <datalist id="holiday-zones">
            {zones.map((z) => (
              <option key={z} value={z} />
            ))}
          </datalist>
          {singleTeam && !isAdmin ? (
            <p className="self-end text-sm text-fg-2">{t('slo.teamTarget', { team: singleTeam.name })}</p>
          ) : (
            <TeamPicker value={team} onChange={setTeam} need="editor" help={t('holidays.teamHelp')} />
          )}
        </div>
        <Field label={t('holidays.tags')} help={t('holidays.tagsHelp')} optional={t('common.optional')} error={errors.tags}>
          <Input name="tags" value={tags} placeholder="reports, billing" autoComplete="off" spellCheck={false} onChange={(event) => setTags(event.target.value)} />
        </Field>
        <Switch checked={alertFreeze} onChange={setAlertFreeze} label={t('holidays.alertFreeze')} description={t('holidays.alertFreezeHelp')} />
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
