import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import { BellOff, BellRing, MonitorSmartphone, Smartphone } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useAllPushDevices, useChannels, usePushDevices, usePushKey } from '../../lib/queries'
import { useIsAdmin } from '../../lib/session'
import { getPushBrowser, PushPermissionError } from '../../lib/webpush'
import { useI18n } from '../../i18n/useI18n'
import type { PushDevice } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'
import { NotifyPrefsPanel } from './NotifyPrefsPanel'

function DeviceRow({ device, current, onRemove, pending }: { device: PushDevice; current: boolean; onRemove: () => void; pending: boolean }) {
  const { t, tn } = useI18n()
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3.5 sm:px-5">
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2">
          <span className="truncate font-medium text-fg">{device.label}</span>
          {current ? <Badge tone="accent">{t('push.thisDevice')}</Badge> : null}
        </p>
        <p className="mt-0.5 truncate text-xs text-fg-3">
          {device.user_email ? `${device.user_email} · ` : ''}
          <span className="font-mono" translate="no">
            {device.service}
          </span>
        </p>
      </div>
      <dl className="grid grid-cols-2 gap-x-6 text-13">
        <div>
          <dt className="text-xs text-fg-3">{t('agents.created')}</dt>
          <dd className="mt-0.5 text-fg-2">
            <RelativeTime value={device.created_at} />
          </dd>
        </div>
        <div>
          <dt className="text-xs text-fg-3">{t('push.lastSuccess')}</dt>
          <dd className="mt-0.5 text-fg-2">
            {device.last_success_at ? <RelativeTime value={device.last_success_at} /> : t('common.never')}
            {device.failures > 0 ? <span className="ml-1.5 text-danger">{tn('push.failures', device.failures)}</span> : null}
          </dd>
        </div>
      </dl>
      <Button size="sm" variant="danger-ghost" onClick={onRemove} loading={pending} aria-label={t('push.removeAction', { name: device.label })}>
        {t('push.remove')}
      </Button>
    </li>
  )
}

/** "Notifications on this device", the caller's devices and, for admins, everyone's. */
export function NotificationsPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const [browser] = useState(getPushBrowser)
  const [support] = useState(() => browser.support())
  const [permission, setPermission] = useState(() => (support === 'ok' ? browser.permission() : 'default'))
  // undefined while reading it from the browser.
  const [endpoint, setEndpoint] = useState<string | null | undefined>(undefined)
  const key = usePushKey(support === 'ok')
  const devices = usePushDevices()
  const all = useAllPushDevices(isAdmin)
  const channels = useChannels()

  useEffect(() => {
    let live = true
    browser
      .endpoint()
      .catch(() => null)
      .then((value) => live && setEndpoint(value))
    return () => {
      live = false
    }
  }, [browser])

  const current = endpoint ? devices.data?.find((d) => d.endpoint === endpoint) : undefined
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: keys.pushDevices })
    void queryClient.invalidateQueries({ queryKey: keys.allPushDevices })
  }

  const turnOn = useMutation({
    mutationFn: async (publicKey: string) => api.addPushDevice(await browser.subscribe(publicKey)),
    onSuccess: (device) => {
      setPermission(browser.permission())
      setEndpoint(device.endpoint ?? null)
      refresh()
      toast.show(t('push.turnedOn'), 'success')
    },
    onError: (error) => {
      if (error instanceof PushPermissionError) {
        setPermission(error.permission)
        if (error.permission !== 'denied') toast.show(t('push.dismissed'), 'error')
      }
    },
  })

  const remove = useMutation({
    mutationFn: async ({ device, any }: { device: PushDevice; any: boolean }) => {
      if (any) await api.removeAnyPushDevice(device.id)
      else await api.removePushDevice(device.id)
      // This browser's own subscription ends with it.
      if (device.id === current?.id) {
        await browser.unsubscribe().catch(() => null)
        setEndpoint(null)
      }
    },
    onSuccess: () => {
      refresh()
      toast.show(t('push.removed'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  const turnOff = useMutation({
    mutationFn: async () => {
      if (current) await api.removePushDevice(current.id)
      await browser.unsubscribe()
      setEndpoint(null)
    },
    onSuccess: () => {
      refresh()
      toast.show(t('push.turnedOff'), 'success')
    },
  })

  const hasChannel = channels.data?.some((c) => c.type === 'webpush' && c.enabled)

  let body
  if (support === 'ios-install') body = <Callout icon={Smartphone}>{t('push.iosInstall')}</Callout>
  else if (support === 'insecure') body = <Callout tone="warning">{t('push.insecure')}</Callout>
  else if (support === 'unsupported') body = <Callout tone="warning">{t('push.unsupported')}</Callout>
  else if (permission === 'denied') body = <Callout tone="warning">{t('push.denied')}</Callout>
  else {
    const on = Boolean(current)
    const Icon = on ? BellRing : BellOff
    body = (
      <div className="space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="flex items-center gap-2.5 text-sm text-fg" role="status">
            <span className={on ? 'grid size-8 place-items-center rounded-lg bg-success-soft text-success' : 'grid size-8 place-items-center rounded-lg bg-surface-2 text-fg-3'}>
              <Icon className="size-4" aria-hidden="true" />
            </span>
            {endpoint === undefined || devices.isPending ? t('common.loading') : on ? t('push.on') : t('push.off')}
          </p>
          {on ? (
            <Button onClick={() => turnOff.mutate()} loading={turnOff.isPending}>
              {t('push.turnOff')}
            </Button>
          ) : (
            <Button
              variant="primary"
              icon={<BellRing className="size-4" aria-hidden="true" />}
              disabled={!key.data || endpoint === undefined || devices.isPending}
              loading={turnOn.isPending}
              onClick={() => key.data && turnOn.mutate(key.data.public_key)}
            >
              {t('push.turnOn')}
            </Button>
          )}
        </div>
        {turnOn.isError && !(turnOn.error instanceof PushPermissionError) ? <InlineError>{errorMessage(turnOn.error, t)}</InlineError> : null}
        {turnOff.isError ? <InlineError>{errorMessage(turnOff.error, t)}</InlineError> : null}
        {key.isError ? <InlineError>{errorMessage(key.error, t)}</InlineError> : null}
      </div>
    )
  }

  return (
    <div className="space-y-5">
      <NotifyPrefsPanel />
      <Panel id="push-device" title={t('push.title')} description={t('push.lead')} icon={<BellRing className="size-4" aria-hidden="true" />}>
        <div className="space-y-4">
          {body}
          {channels.data && !hasChannel ? (
            <Callout>
              {isAdmin ? (
                <>
                  {t('push.noChannelAdmin')}{' '}
                  <Link to="/notifications" className="font-medium text-accent-text underline-offset-2 hover:underline">
                    {t('push.openChannels')}
                  </Link>
                </>
              ) : (
                t('push.noChannelViewer')
              )}
            </Callout>
          ) : null}
          {isAdmin && key.data && !key.data.subject_set ? <Callout tone="warning">{t('push.subjectMissing')}</Callout> : null}
        </div>
      </Panel>

      <Panel id="push-devices" title={t('push.devices')} description={t('push.devicesLead')} icon={<MonitorSmartphone className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
        {devices.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : devices.isError ? (
          <ErrorState error={devices.error} onRetry={() => devices.refetch()} />
        ) : devices.data.length === 0 ? (
          <EmptyState compact className="px-4 pb-4 sm:px-5" icon={MonitorSmartphone} title={t('push.emptyTitle')} body={t('push.emptyBody')} />
        ) : (
          <ul className="divide-y divide-border">
            {devices.data.map((device) => (
              <DeviceRow
                key={device.id}
                device={device}
                current={device.id === current?.id}
                pending={remove.isPending && remove.variables?.device.id === device.id}
                onRemove={() => remove.mutate({ device, any: false })}
              />
            ))}
          </ul>
        )}
      </Panel>

      {isAdmin ? (
        <Panel id="push-all" title={t('push.allTitle')} description={t('push.allLead')} bodyClassName="p-0 sm:p-0">
          {all.isPending ? (
            <LoadingRegion label={t('common.loading')}>
              <SkeletonRows rows={2} />
            </LoadingRegion>
          ) : all.isError ? (
            <ErrorState error={all.error} onRetry={() => all.refetch()} />
          ) : all.data.length === 0 ? (
            <EmptyState compact className="px-4 pb-4 sm:px-5" icon={MonitorSmartphone} title={t('push.allEmpty')} />
          ) : (
            <ul className="divide-y divide-border">
              {all.data.map((device) => (
                <DeviceRow
                  key={device.id}
                  device={device}
                  current={device.id === current?.id}
                  pending={remove.isPending && remove.variables?.device.id === device.id}
                  onRemove={() => remove.mutate({ device, any: true })}
                />
              ))}
            </ul>
          )}
        </Panel>
      ) : null}
    </div>
  )
}
