import { useMemo, useState, type FormEvent } from 'react'
import { BellOff, CalendarRange, Clock } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useHosts, useTags } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { useNow } from '../../lib/now'
import { SILENCE_PRESETS, SILENCE_REASON_MAX, WEEKLY_DURATIONS, formatSpan, localInputValue, weekOrder, weekdayNames } from '../../lib/silences'
import type { SilenceInput, SilenceScope } from '../../lib/types'
import { Dialog } from '../../components/ui/Dialog'
import { Button } from '../../components/ui/Button'
import { Checkbox, Field, Input, Segmented, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'
import { TeamPicker } from '../../components/teams/TeamPicker'
import { EVERY_TEAM } from '../../lib/teams'

type When = 'once' | 'weekly'
type Preset = (typeof SILENCE_PRESETS)[number] | 'custom'

export interface SilenceTarget {
  scope: SilenceScope
  hostId?: number
  jobId?: number
  /** What is silenced, for the title: a host name or a job label. */
  name?: string
}

/** Creates a silence for everything, a host or a job. */
export function SilenceDialog({ open, onClose, target }: { open: boolean; onClose: () => void; target?: SilenceTarget }) {
  const { t, locale } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const hosts = useHosts(open && !target)
  const [scope, setScope] = useState<SilenceScope>(target?.scope ?? 'all')
  const [hostId, setHostId] = useState<string>(target?.hostId ? String(target.hostId) : '')
  const tags = useTags(open && !target)
  const [tag, setTag] = useState('')
  const [when, setWhen] = useState<When>('once')
  const [preset, setPreset] = useState<Preset>(60)
  const [until, setUntil] = useState(() => localInputValue(new Date(Date.now() + 2 * 3600_000)))
  const [days, setDays] = useState<number[]>([0])
  const [start, setStart] = useState('02:00')
  const [length, setLength] = useState<number>(120)
  const [timezone, setTimezone] = useState(() => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
  const [reason, setReason] = useState('')
  const [team, setTeam] = useState<number | undefined>(undefined)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const now = useNow()
  const names = useMemo(() => weekdayNames(locale, 'short'), [locale])

  const create = useMutation({
    mutationFn: (body: SilenceInput) => api.createSilence(body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.silences })
      toast.show(t('silences.created'), 'success')
      onClose()
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const body: SilenceInput = { scope, reason: reason.trim() || undefined }
    if (scope === 'host') {
      if (!hostId) found.host = t('channels.required')
      else body.host_id = Number(hostId)
    }
    if (scope === 'job' && target?.jobId) body.job_id = target.jobId
    if (scope === 'tag') {
      if (!tag) found.tag = t('channels.required')
      else body.tag = tag
    }
    // A host or a job has its own team.
    if ((scope === 'tag' || scope === 'all') && team !== undefined && team !== EVERY_TEAM) body.team_id = team
    if (when === 'once') {
      if (preset === 'custom') {
        const end = new Date(until)
        if (Number.isNaN(end.getTime()) || end.getTime() <= Date.now()) found.until = t('silences.untilFuture')
        else body.ends_at = end.toISOString()
      } else {
        body.duration_minutes = preset
      }
    } else {
      if (!days.length) found.days = t('silences.daysRequired')
      if (!/^\d{2}:\d{2}$/.test(start)) found.start = t('channels.required')
      body.weekly = { days: [...days].sort((a, b) => a - b), start, duration_minutes: length, timezone: timezone.trim() || 'UTC' }
    }
    if (reason.trim().length > SILENCE_REASON_MAX) found.reason = t('silences.reasonTooLong', { max: SILENCE_REASON_MAX })
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLElement>(`[name="${first}"]`)?.focus()
      return
    }
    create.mutate(body)
  }

  const title = target?.name ? t('silences.newFor', { name: target.name }) : t('silences.new')

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={title}
      description={t('silences.newLead')}
      icon={<BellOff className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="silence-form" variant="primary" loading={create.isPending}>
            {t('silences.create')}
          </Button>
        </>
      }
    >
      <form id="silence-form" onSubmit={submit} className="space-y-4" noValidate>
        {!target ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('silences.scope')}>
              <Select name="scope" value={scope} onChange={(e) => setScope(e.target.value as SilenceScope)}>
                <option value="all">{t('silences.scope.all')}</option>
                <option value="host">{t('silences.scope.host')}</option>
                <option value="tag">{t('silences.scope.tag')}</option>
              </Select>
            </Field>
            {scope === 'tag' ? (
              <Field label={t('tags.tag')} error={errors.tag} help={t('silences.tagHelp')}>
                <Select name="tag" value={tag} onChange={(e) => setTag(e.target.value)}>
                  <option value="">{t('silences.chooseTag')}</option>
                  {(tags.data ?? []).map((c) => (
                    <option key={c.tag} value={c.tag}>
                      {c.tag}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : null}
            {scope === 'host' ? (
              <Field label={t('job.host')} error={errors.host}>
                <Select name="host" value={hostId} onChange={(e) => setHostId(e.target.value)}>
                  <option value="">{t('silences.chooseHost')}</option>
                  {(hosts.data ?? []).map((h) => (
                    <option key={h.id} value={h.id}>
                      {h.hostname}
                    </option>
                  ))}
                </Select>
              </Field>
            ) : null}
            {scope === 'tag' || scope === 'all' ? <TeamPicker value={team} onChange={setTeam} need="editor" allowAll help={t('silences.teamHelp')} /> : null}
          </div>
        ) : null}

        <fieldset className="space-y-3">
          <legend className="mb-2 text-13 font-medium text-fg">{t('silences.when')}</legend>
          <Segmented<When>
            label={t('silences.when')}
            value={when}
            onChange={setWhen}
            className="flex w-full [&>button]:flex-1"
            options={[
              { value: 'once', label: t('silences.once'), icon: Clock },
              { value: 'weekly', label: t('silences.weekly'), icon: CalendarRange },
            ]}
          />
          {when === 'once' ? (
            <>
              <Segmented<string>
                label={t('silences.duration')}
                value={String(preset)}
                onChange={(value) => setPreset(value === 'custom' ? 'custom' : (Number(value) as Preset))}
                size="sm"
                className="flex w-full [&>button]:flex-1"
                options={[...SILENCE_PRESETS.map((minutes) => ({ value: String(minutes), label: formatSpan(minutes, locale) })), { value: 'custom', label: t('silences.custom') }]}
              />
              {preset === 'custom' ? (
                <Field label={t('silences.until')} error={errors.until}>
                  <Input name="until" type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} className="tabular w-60" />
                </Field>
              ) : (
                <p className="text-13 text-fg-3">{t('silences.endsAt', { time: f.shortDateTime(new Date(now.getTime() + preset * 60_000)) })}</p>
              )}
            </>
          ) : (
            <>
              <fieldset>
                <legend className="mb-1.5 text-13 text-fg-2">{t('silences.days')}</legend>
                <div className="grid grid-cols-4 gap-2">
                  {weekOrder(locale).map((day) => (
                    <Checkbox
                      key={day}
                      name={day === weekOrder(locale)[0] ? 'days' : undefined}
                      label={names[day]!}
                      className="justify-center px-2"
                      checked={days.includes(day)}
                      onChange={(e) => setDays((list) => (e.target.checked ? [...list, day] : list.filter((d) => d !== day)))}
                    />
                  ))}
                </div>
                {errors.days ? (
                  <p role="alert" className="mt-1.5 text-13 text-danger">
                    {errors.days}
                  </p>
                ) : null}
              </fieldset>
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label={t('silences.start')} error={errors.start}>
                  <Input name="start" type="time" value={start} onChange={(e) => setStart(e.target.value)} className="tabular" />
                </Field>
                <Field label={t('silences.for')}>
                  <Select name="length" value={length} onChange={(e) => setLength(Number(e.target.value))}>
                    {WEEKLY_DURATIONS.map((minutes) => (
                      <option key={minutes} value={minutes}>
                        {formatSpan(minutes, locale)}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label={t('host.timezone')}>
                  <Input name="timezone" value={timezone} onChange={(e) => setTimezone(e.target.value)} autoComplete="off" spellCheck={false} />
                </Field>
              </div>
            </>
          )}
        </fieldset>
        <Field label={t('silences.reason')} error={errors.reason} optional={t('common.optional')}>
          <Input
            name="reason"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder={t('silences.reasonPlaceholder')}
            maxLength={SILENCE_REASON_MAX + 20}
            autoComplete="off"
          />
        </Field>
        <p className="text-13 text-fg-3">{t('silences.recorded')}</p>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}
