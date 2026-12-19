import { useId, useMemo, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { SlidersHorizontal } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useChannels, useNotifyPrefs, useTags } from '../../lib/queries'
import { localTimeZone, timeZones } from '../../lib/timezones'
import { useI18n } from '../../i18n/useI18n'
import type { NotifyPrefs, Severity } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Checkbox, Field, Input, Switch } from '../../components/ui/Form'
import { Callout, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { TagInput } from '../../components/tags/TagInput'

/** The server keeps at most this many owner channels. */
const OWNER_CHANNELS_MAX = 10
import { useToast } from '../../components/ui/toast-context'

const SEVERITIES: Severity[] = ['critical', 'warning', 'info']

function PrefsForm({ prefs }: { prefs: NotifyPrefs }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const tags = useTags()
  const zones = useMemo(() => timeZones(), [])
  const listId = useId()
  const [email, setEmail] = useState(prefs.email)
  const [severities, setSeverities] = useState<Severity[]>(prefs.severities)
  const [only, setOnly] = useState(prefs.tags)
  const [quiet, setQuiet] = useState(prefs.quiet_start !== '')
  const [start, setStart] = useState(prefs.quiet_start || '22:00')
  const [end, setEnd] = useState(prefs.quiet_end || '07:00')
  const [zone, setZone] = useState(prefs.quiet_timezone || localTimeZone())
  const [critical, setCritical] = useState(prefs.quiet_critical)
  const channels = useChannels()
  const [owned, setOwned] = useState<number[]>(prefs.owner_channels ?? [])

  const save = useMutation({
    mutationFn: () =>
      api.saveNotifyPrefs({
        email,
        tags: only,
        severities: SEVERITIES.filter((s) => severities.includes(s)),
        quiet_start: quiet ? start : '',
        quiet_end: quiet ? end : '',
        quiet_timezone: quiet ? zone.trim() : '',
        quiet_critical: critical,
        owner_channels: owned,
      }),
    onSuccess: (data) => {
      queryClient.setQueryData(keys.notifyPrefs, data)
      toast.show(t('prefs.saved'), 'success')
    },
  })

  const confirm = useMutation({ mutationFn: api.sendEmailConfirmation })

  const toggle = (s: Severity, on: boolean) => setSeverities((cur) => (on ? [...cur, s] : cur.filter((x) => x !== s)))

  return (
    <form
      className="space-y-5"
      onSubmit={(event) => {
        event.preventDefault()
        save.mutate()
      }}
    >
      <fieldset className="space-y-2">
        <legend className="mb-2 text-sm font-medium text-fg">{t('prefs.severities')}</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {SEVERITIES.map((s) => (
            <Checkbox
              key={s}
              name={`severity-${s}`}
              checked={severities.includes(s)}
              onChange={(event) => toggle(s, event.target.checked)}
              label={
                <span>
                  <span className="block">{t(`prefs.severity.${s}`)}</span>
                  <span className="block text-xs text-fg-3">{t(`prefs.severity.${s}Help`)}</span>
                </span>
              }
            />
          ))}
        </div>
        {severities.length === 0 ? <p className="text-xs text-fg-3">{t('prefs.nothing')}</p> : null}
      </fieldset>

      <TagInput label={t('prefs.tags')} help={t('prefs.tagsHelp')} name="prefs-tags" value={only} onChange={setOnly} suggestions={tags.data?.map((x) => x.tag) ?? []} />

      <div className="space-y-3 rounded-lg border border-border p-3 sm:p-4">
        <Switch checked={quiet} onChange={setQuiet} label={t('prefs.quiet')} description={t('prefs.quietHelp')} />
        {quiet ? (
          <>
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label={t('prefs.from')}>
                <Input type="time" name="quiet_start" value={start} onChange={(event) => setStart(event.target.value)} required />
              </Field>
              <Field label={t('prefs.to')}>
                <Input type="time" name="quiet_end" value={end} onChange={(event) => setEnd(event.target.value)} required />
              </Field>
              <Field label={t('host.timezone')}>
                <Input name="quiet_timezone" value={zone} onChange={(event) => setZone(event.target.value)} list={listId} autoComplete="off" spellCheck={false} />
              </Field>
            </div>
            <datalist id={listId}>
              {zones.map((z) => (
                <option key={z} value={z} />
              ))}
            </datalist>
            <Switch checked={critical} onChange={setCritical} label={t('prefs.quietCritical')} description={t('prefs.quietCriticalHelp')} />
          </>
        ) : null}
      </div>

      {channels.data?.length ? (
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium text-fg">{t('prefs.ownerChannels')}</legend>
          <p className="text-xs text-fg-3">{t('prefs.ownerChannelsHelp')}</p>
          <div className="grid gap-2 sm:grid-cols-2">
            {channels.data.map((channel) => (
              <Checkbox
                key={channel.id}
                name={`owner-channel-${channel.id}`}
                checked={owned.includes(channel.id)}
                disabled={!owned.includes(channel.id) && owned.length >= OWNER_CHANNELS_MAX}
                onChange={(event) => setOwned((cur) => (event.target.checked ? [...cur, channel.id] : cur.filter((id) => id !== channel.id)))}
                label={<span translate="no">{channel.name}</span>}
              />
            ))}
          </div>
        </fieldset>
      ) : null}

      <div className="space-y-3">
        <Switch
          checked={email}
          onChange={setEmail}
          disabled={!prefs.smtp_configured}
          label={t('prefs.email')}
          description={prefs.smtp_configured ? t('prefs.emailHelp', { address: prefs.address }) : t('prefs.noSmtp')}
        />
        {prefs.smtp_configured && email && !prefs.email_verified ? (
          <Callout tone="warning">
            <span className="block">{t('prefs.unconfirmed', { address: prefs.address })}</span>
            <Button className="mt-2" size="sm" loading={confirm.isPending} disabled={confirm.isSuccess} onClick={() => confirm.mutate()}>
              {confirm.isSuccess ? t('prefs.confirmSent') : t('prefs.confirm')}
            </Button>
            {confirm.isError ? <InlineError>{errorMessage(confirm.error, t)}</InlineError> : null}
          </Callout>
        ) : null}
      </div>

      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      <div className="flex justify-end">
        <Button type="submit" variant="primary" loading={save.isPending}>
          {t('common.save')}
        </Button>
      </div>
    </form>
  )
}

/** What reaches the signed-in account, by email and on its browsers. */
export function NotifyPrefsPanel() {
  const { t } = useI18n()
  const prefs = useNotifyPrefs()
  return (
    <Panel id="notify-prefs" title={t('prefs.title')} description={t('prefs.lead')} icon={<SlidersHorizontal className="size-4" aria-hidden="true" />}>
      {prefs.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={3} />
        </LoadingRegion>
      ) : prefs.isError ? (
        <ErrorState error={prefs.error} onRetry={() => prefs.refetch()} />
      ) : (
        <div className="space-y-4">
          {!prefs.data.set ? <Callout>{t('prefs.defaults')}</Callout> : null}
          <PrefsForm prefs={prefs.data} />
        </div>
      )}
    </Panel>
  )
}
