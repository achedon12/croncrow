import { useMemo, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarRange, Send } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { weekOrder, weekdayNames } from '../../lib/silences'
import type { Settings } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

function timeZones(): string[] {
  try {
    return (Intl as unknown as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') ?? []
  } catch {
    return []
  }
}

/** When the weekly digest goes out, and a button to send it now. */
export function DigestPanel({ settings }: { settings: Settings }) {
  const { t, tn, locale } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const days = useMemo(() => weekdayNames(locale, 'long'), [locale])
  const zones = useMemo(() => timeZones(), [])
  const [timezone, setTimezone] = useState(settings.digest_timezone || 'UTC')

  const save = useMutation({
    mutationFn: api.updateSettings,
    onSuccess: (updated) => {
      queryClient.setQueryData(keys.settings, updated)
      toast.show(t('digest.saved'), 'success')
    },
  })

  const send = useMutation({
    mutationFn: api.sendDigest,
    onSuccess: (result) => {
      if (result.sent === 0 && result.failed.length === 0) toast.show(t('digest.noChannel'), 'error')
      else if (result.failed.length === 0) toast.show(tn('digest.sent', result.sent), 'success')
      else
        toast.show(
          tn('digest.sentWithFailures', result.sent, {
            failed: result.failed.map((c) => `${c.name} (${c.error})`).join(', '),
          }),
          'error',
        )
      void queryClient.invalidateQueries({ queryKey: keys.channels })
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    save.mutate({
      digest_weekday: Number(form.get('digest_weekday')),
      digest_hour: Number(form.get('digest_hour')),
      digest_timezone: timezone.trim() || 'UTC',
    })
  }

  return (
    <Panel id="digest" title={t('digest.title')} description={t('digest.lead')} icon={<CalendarRange className="size-4" aria-hidden="true" />}>
      <form onSubmit={submit} className="space-y-4" noValidate>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field label={t('digest.day')}>
            <Select name="digest_weekday" defaultValue={String(settings.digest_weekday ?? 1)}>
              {weekOrder(locale).map((day) => (
                <option key={day} value={day}>
                  {days[day]}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('digest.hour')}>
            <Select name="digest_hour" defaultValue={String(settings.digest_hour ?? 8)} className="tabular">
              {Array.from({ length: 24 }, (_, hour) => (
                <option key={hour} value={hour}>
                  {`${String(hour).padStart(2, '0')}:00`}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('host.timezone')}>
            <Input
              name="digest_timezone"
              value={timezone}
              onChange={(event) => setTimezone(event.target.value)}
              list="digest-zones"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <datalist id="digest-zones">
            {zones.map((zone) => (
              <option key={zone} value={zone} />
            ))}
          </datalist>
        </div>
        <p className="text-xs leading-relaxed text-fg-3">
          {settings.digest_next_at ? t('digest.next', { when: f.dateTime(settings.digest_next_at) }) : null}{' '}
          {settings.digest_last_sent_at ? t('digest.last', { when: f.dateTime(settings.digest_last_sent_at) }) : t('digest.never')}
        </p>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        {send.isError ? <InlineError>{errorMessage(send.error, t)}</InlineError> : null}
        <div className="flex flex-wrap justify-end gap-2">
          <Button onClick={() => send.mutate()} loading={send.isPending} icon={<Send className="size-4" aria-hidden="true" />}>
            {send.isPending ? t('channels.testing') : t('digest.sendNow')}
          </Button>
          <Button type="submit" variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Panel>
  )
}
