import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarRange, CircleAlert, Pencil, Plus, Send, Trash2, TriangleAlert } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useChannels, useSettings } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Channel } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { ALERT_KIND } from '../../components/ui/status'
import { ChannelFormDialog } from './ChannelForm'
import { CHANNEL_ICON, channelTarget, parseUserIds } from '../../lib/channels'
import { useIsAdmin } from '../../lib/session'
import { TagChips } from '../../components/tags/TagChips'
import { EscalationSection } from './EscalationSection'

function ChannelCard({
  channel,
  smtpMissing,
  canEdit,
  onEdit,
  onDelete,
}: {
  channel: Channel
  smtpMissing: boolean
  canEdit: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const Icon = CHANNEL_ICON[channel.type]
  const pushUsers = parseUserIds(channel.config.users).length
  const target =
    channel.type !== 'webpush' ? channelTarget(channel) : pushUsers ? tn('channels.webpushTargetSome', pushUsers) : t('channels.webpushTargetAll')
  const test = useMutation({
    mutationFn: () => api.testChannel(channel.id),
    onSuccess: () => toast.show(t('channels.testSent', { name: channel.name }), 'success'),
    onError: (error) => toast.show(t('channels.testFailed', { message: errorMessage(error, t) }), 'error'),
  })

  return (
    <li className={cn('flex flex-col rounded-xl border border-border bg-surface shadow-xs', !channel.enabled && 'bg-surface/60')}>
      <div className="flex items-start gap-3 p-4 sm:p-5">
        <span className={cn('grid size-10 shrink-0 place-items-center rounded-lg', channel.enabled ? 'bg-accent-soft text-accent-text' : 'bg-surface-2 text-fg-3')}>
          <Icon className="size-5" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="truncate text-[0.9375rem] font-semibold text-fg">{channel.name}</span>
            {!channel.enabled ? (
              <span className="rounded-full bg-surface-2 px-2 py-0.5 text-xs font-medium text-fg-3">{t('channels.disabled')}</span>
            ) : null}
          </p>
          <p className="mt-0.5 text-xs text-fg-3">{t(`channels.type.${channel.type}`)}</p>
        </div>
        {canEdit ? (
        <div className="-mr-1.5 -mt-1 flex items-center" role="group" aria-label={t('channels.actions', { name: channel.name })}>
          <IconButton label={`${t('common.edit')} ${channel.name}`} size="sm" onClick={onEdit}>
            <Pencil className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton label={`${t('common.delete')} ${channel.name}`} size="sm" onClick={onDelete} className="hover:bg-danger-soft hover:text-danger">
            <Trash2 className="size-4" aria-hidden="true" />
          </IconButton>
        </div>
        ) : null}
      </div>

      <div className="flex-1 space-y-3 px-4 pb-4 sm:px-5">
        <p className="truncate rounded-md border border-border bg-surface-2/60 px-2.5 py-1.5 font-mono text-xs text-fg-2" translate="no" title={target}>
          {target}
        </p>
        {channel.last_error ? (
          <p className="flex items-start gap-1.5 text-13 text-danger">
            <CircleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            <span className="min-w-0 wrap-break-word">{t('channels.lastError', { error: channel.last_error })}</span>
          </p>
        ) : channel.type === 'email' && smtpMissing ? (
          <p className="flex items-start gap-1.5 text-13 text-warning">
            <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
            <span className="min-w-0">{t('channels.smtpMissing')}</span>
          </p>
        ) : null}
        <div>
          <p className="text-xs text-fg-3">{t('channels.events')}</p>
          <ul className="mt-1.5 flex flex-wrap gap-1.5" aria-label={t('channels.events')}>
            {channel.events.map((event) => {
              const EventIcon = event === 'digest' ? CalendarRange : ALERT_KIND[event].icon
              return (
                <li key={event} className="inline-flex items-center gap-1 rounded-md border border-border px-1.5 py-0.5 text-xs text-fg-2">
                  <EventIcon className="size-3 text-fg-3" aria-hidden="true" />
                  {t(`channels.event.${event}`)}
                </li>
              )
            })}
          </ul>
        </div>
        {channel.tags?.length || channel.exclude_tags?.length ? (
          <div className="space-y-1.5 text-xs text-fg-3">
            {channel.tags?.length ? (
              <div className="flex flex-wrap items-center gap-1.5">
                {t('channels.onlyTagged')}
                <TagChips tags={channel.tags} />
              </div>
            ) : null}
            {channel.exclude_tags?.length ? (
              <div className="flex flex-wrap items-center gap-1.5">
                {t('channels.exceptTagged')}
                <TagChips tags={channel.exclude_tags} />
              </div>
            ) : null}
          </div>
        ) : null}
      </div>

      {canEdit ? (
      <div className="flex items-center justify-end border-t border-border px-4 py-2.5 sm:px-5">
        <Button
          size="sm"
          variant="ghost"
          onClick={() => test.mutate()}
          loading={test.isPending}
          disabled={!channel.enabled}
          icon={<Send className="size-4" aria-hidden="true" />}
        >
          {test.isPending ? t('channels.testing') : t('channels.test')}
        </Button>
      </div>
      ) : null}
    </li>
  )
}

export function ChannelsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('channels.title'))
  const channels = useChannels()
  const settings = useSettings()
  const queryClient = useQueryClient()
  const toast = useToast()
  const [editing, setEditing] = useState<{ channel: Channel | null; key: number } | null>(null)
  const [deleting, setDeleting] = useState<Channel | null>(null)

  const remove = useMutation({
    mutationFn: (id: number) => api.deleteChannel(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.channels })
      setDeleting(null)
      toast.show(t('channels.deleted'), 'success')
    },
  })

  const isAdmin = useIsAdmin()
  const openNew = () => setEditing({ channel: null, key: Date.now() })
  const add = !isAdmin ? null : (
    <Button variant="primary" onClick={openNew} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('channels.add')}
    </Button>
  )

  return (
    <>
      <PageHeader title={t('channels.title')} lead={t('channels.lead')} actions={channels.data?.length ? add : null} />
      {channels.isPending ? (
        <LoadingRegion label={t('common.loading')} className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-56 rounded-xl" />
          ))}
        </LoadingRegion>
      ) : channels.isError ? (
        <Card>
          <ErrorState error={channels.error} onRetry={() => channels.refetch()} />
        </Card>
      ) : channels.data.length === 0 ? (
        <Card>
          <EmptyState icon={Send} title={t('channels.emptyTitle')} body={t('channels.emptyBody')} action={add} />
        </Card>
      ) : (
        <ul className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {channels.data.map((channel) => (
            <ChannelCard
              key={channel.id}
              channel={channel}
              smtpMissing={settings.data?.smtp_configured === false}
              canEdit={isAdmin}
              onEdit={() => setEditing({ channel, key: Date.now() })}
              onDelete={() => {
                remove.reset()
                setDeleting(channel)
              }}
            />
          ))}
        </ul>
      )}

      {channels.data ? <EscalationSection channels={channels.data} isAdmin={isAdmin} /> : null}

      {editing ? <ChannelFormDialog key={editing.key} open channel={editing.channel} onClose={() => setEditing(null)} /> : null}

      <ConfirmDialog
        open={deleting !== null}
        title={t('channels.deleteTitle', { name: deleting?.name ?? '' })}
        body={t('channels.deleteBody')}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
