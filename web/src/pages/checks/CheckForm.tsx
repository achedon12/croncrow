import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { CalendarClock, RadioTower, Repeat } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useScheduleWarnings } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { humanizeSchedule } from '../../lib/schedule'
import { CHECK_GRACE, CHECK_NAME_MAX, PERIOD, PERIOD_SECONDS, splitPeriod, type PeriodUnit } from '../../lib/checks'
import type { Job, JobDetail, PushCheckInput } from '../../lib/types'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Field, Input, Segmented, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { ScheduleHints } from '../../components/jobs/ScheduleHints'
import { TeamPicker } from '../../components/teams/TeamPicker'

type Mode = 'period' | 'schedule'

function timeZones(): string[] {
  try {
    return (Intl as unknown as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') ?? []
  } catch {
    return []
  }
}

/** Creates a push check, or edits one (`check` given). */
export function CheckForm({ open, onClose, check, onSaved }: { open: boolean; onClose: () => void; check?: Job; onSaved?: (job: JobDetail) => void }) {
  const { t, locale } = useI18n()
  const queryClient = useQueryClient()
  const initialPeriod = check?.check?.period_seconds ? splitPeriod(check.check.period_seconds) : { value: 1, unit: 'days' as PeriodUnit }
  const [name, setName] = useState(check?.label ?? '')
  const [mode, setMode] = useState<Mode>(check && !check.check?.period_seconds ? 'schedule' : 'period')
  const [period, setPeriod] = useState(String(initialPeriod.value))
  const [unit, setUnit] = useState<PeriodUnit>(initialPeriod.unit)
  const [schedule, setSchedule] = useState(check && !check.check?.period_seconds ? check.schedule : '0 3 * * *')
  const [timezone, setTimezone] = useState(check?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
  const [grace, setGrace] = useState(check ? String(check.grace_minutes) : '')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [team, setTeam] = useState<number | undefined>(undefined)
  const zones = useMemo(() => timeZones(), [])
  const human = mode === 'schedule' ? humanizeSchedule(schedule, 'cron', locale) : null
  // Hints about the schedule, once typing pauses.
  const [typed, setTyped] = useState({ schedule: '', timezone: '' })
  useEffect(() => {
    const expr = schedule.trim()
    const cron = expr.split(/\s+/).length === 5 || (expr.startsWith('@') && expr.toLowerCase() !== '@reboot')
    const next = { schedule: mode === 'schedule' && cron ? expr : '', timezone: timezone.trim() }
    const timer = setTimeout(() => setTyped(next), 400)
    return () => clearTimeout(timer)
  }, [mode, schedule, timezone])
  const hints = useScheduleWarnings(typed.schedule, typed.timezone)

  const save = useMutation({
    mutationFn: (body: PushCheckInput & { name: string }) => (check ? api.updateCheck(check.id, body) : api.createCheck(body)),
    onSuccess: (job) => {
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      if (check) queryClient.setQueryData<JobDetail>(keys.job(check.id), job)
      onSaved?.(job)
      onClose()
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: PushCheckInput & { name: string } = { name: name.trim() }
    if (!body.name) found.name = t('channels.required')
    else if (body.name.length > CHECK_NAME_MAX) found.name = t('checks.nameTooLong', { max: CHECK_NAME_MAX })
    if (mode === 'period') {
      const seconds = Number(period) * PERIOD_SECONDS[unit]
      if (!Number.isInteger(Number(period)) || seconds < PERIOD.min || seconds > PERIOD.max) found.period = t('checks.periodRange')
      body.period_seconds = seconds
    } else {
      if (!schedule.trim()) found.schedule = t('channels.required')
      else if (!humanizeSchedule(schedule, 'cron', locale) && schedule.trim().split(/\s+/).length !== 5) found.schedule = t('checks.scheduleInvalid')
      body.schedule = schedule.trim()
      body.timezone = timezone.trim() || 'UTC'
    }
    if (grace.trim()) {
      const g = Number(grace)
      if (!Number.isInteger(g) || g < CHECK_GRACE.min || g > CHECK_GRACE.max) found.grace = t('settings.range', CHECK_GRACE)
      else body.grace_minutes = g
    }
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    if (!check && team !== undefined) body.team_id = team
    save.mutate(body)
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={check ? t('checks.edit') : t('checks.new')}
      description={check ? undefined : t('checks.newLead')}
      icon={<RadioTower className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="check-form" variant="primary" loading={save.isPending}>
            {check ? t('common.save') : t('checks.create')}
          </Button>
        </>
      }
    >
      <form id="check-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('checks.name')} error={errors.name}>
          <Input name="name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('checks.namePlaceholder')} autoComplete="off" required />
        </Field>
        {check ? null : <TeamPicker value={team} onChange={setTeam} need="editor" />}
        <fieldset className="space-y-3">
          <legend className="mb-2 text-13 font-medium text-fg">{t('checks.expected')}</legend>
          <Segmented<Mode>
            label={t('checks.expected')}
            value={mode}
            onChange={setMode}
            className="flex w-full [&>button]:flex-1"
            options={[
              { value: 'period', label: t('checks.modePeriod'), icon: Repeat },
              { value: 'schedule', label: t('checks.modeSchedule'), icon: CalendarClock },
            ]}
          />
          {mode === 'period' ? (
            <div>
              <div className="flex items-start gap-2">
                <Field label={t('checks.every')} error={errors.period}>
                  <Input
                    name="period"
                    type="number"
                    inputMode="numeric"
                    min={1}
                    value={period}
                    onChange={(e) => setPeriod(e.target.value)}
                    className="tabular w-24"
                    autoComplete="off"
                  />
                </Field>
                <div className="pt-[1.625rem]">
                  <Select name="unit" value={unit} onChange={(e) => setUnit(e.target.value as PeriodUnit)} aria-label={t('checks.unit')} wrapperClassName="w-40">
                    {(['minutes', 'hours', 'days'] as const).map((u) => (
                      <option key={u} value={u}>
                        {t(`checks.unit.${u}`)}
                      </option>
                    ))}
                  </Select>
                </div>
              </div>
              <p className="mt-1.5 text-xs leading-relaxed text-fg-3">{t('checks.periodHelp')}</p>
            </div>
          ) : (
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
              <Field label={t('checks.schedule')} help={human ?? t('checks.scheduleHelp')} error={errors.schedule}>
                <Input name="schedule" value={schedule} onChange={(e) => setSchedule(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} translate="no" />
              </Field>
              <Field label={t('host.timezone')}>
                <Input name="timezone" value={timezone} onChange={(e) => setTimezone(e.target.value)} list="check-zones" autoComplete="off" spellCheck={false} />
              </Field>
              <datalist id="check-zones">
                {zones.map((zone) => (
                  <option key={zone} value={zone} />
                ))}
              </datalist>
              {typed.schedule && hints.data ? <ScheduleHints warnings={hints.data} className="sm:col-span-2" /> : null}
            </div>
          )}
        </fieldset>
        <Field
          label={
            <>
              {t('job.grace')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
            </>
          }
          help={t('checks.graceHelp')}
          error={errors.grace}
          optional={t('common.optional')}
        >
          <Input
            name="grace"
            type="number"
            inputMode="numeric"
            min={CHECK_GRACE.min}
            max={CHECK_GRACE.max}
            value={grace}
            onChange={(e) => setGrace(e.target.value)}
            className="tabular w-28"
            autoComplete="off"
          />
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
