import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleAlert, Pencil, Plus, Send, Trash2, TriangleAlert } from 'lucide-react'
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
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { ChannelFormDialog } from './ChannelForm'
import { CHANNEL_ICON, channelTarget } from '../../lib/channels'

function ChannelRow({
  channel,
  smtpMissing,
  onEdit,
  onDelete,
}: {
  channel: Channel
  smtpMissing: boolean
  onEdit: () => void
  onDelete: () => void
}) {
  const { t } = useI18n()
  const toast = useToast()
  const Icon = CHANNEL_ICON[channel.type]
  const test = useMutation({
    mutationFn: () => api.testChannel(channel.id),
    onSuccess: () => toast.show(t('channels.testSent', { name: channel.name })),
    onError: (error) => toast.show(t('channels.testFailed', { message: errorMessage(error, t) }), 'error'),
  })

  return (
    <li className="flex flex-col gap-3 px-4 py-4 sm:flex-row sm:items-center sm:gap-4 sm:px-5">
      <div className="flex min-w-0 flex-1 items-start gap-3">
        <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-subtle text-fg">
          <Icon className="size-[1.125rem]" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="truncate font-medium text-fg">{channel.name}</span>
            <span className="text-sm text-muted">{t(`channels.type.${channel.type}`)}</span>
            {!channel.enabled ? (
              <span className="rounded-full bg-neutral-soft px-2 py-0.5 text-xs font-medium text-neutral">{t('channels.disabled')}</span>
            ) : null}
          </p>
          <p className="mt-0.5 truncate font-mono text-[0.8125rem] text-muted" translate="no">
            {channelTarget(channel)}
          </p>
          {channel.last_error ? (
            <p className="mt-1 flex items-start gap-1.5 text-[0.8125rem] text-danger">
              <CircleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
              <span className="min-w-0 break-words">{t('channels.lastError', { error: channel.last_error })}</span>
            </p>
          ) : channel.type === 'email' && smtpMissing ? (
            <p className="mt-1 flex items-start gap-1.5 text-[0.8125rem] text-warn">
              <TriangleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
              <span className="min-w-0">{t('channels.smtpMissing')}</span>
            </p>
          ) : null}
          <ul className="mt-2 flex flex-wrap gap-1.5" aria-label={t('channels.events')}>
            {channel.events.map((event) => (
              <li key={event} className="rounded-md border border-line px-1.5 py-0.5 text-xs text-muted">
                {t(`channels.event.${event}`)}
              </li>
            ))}
          </ul>
        </div>
      </div>
      <div className="flex items-center gap-1 sm:shrink-0" role="group" aria-label={t('channels.actions', { name: channel.name })}>
        <Button
          size="sm"
          onClick={() => test.mutate()}
          loading={test.isPending}
          disabled={!channel.enabled}
          icon={<Send className="size-4" aria-hidden="true" />}
          className="flex-1 sm:flex-none"
        >
          {test.isPending ? t('channels.testing') : t('channels.test')}
        </Button>
        <IconButton label={`${t('common.edit')} ${channel.name}`} size="sm" onClick={onEdit}>
          <Pencil className="size-4" aria-hidden="true" />
        </IconButton>
        <IconButton label={`${t('common.delete')} ${channel.name}`} size="sm" onClick={onDelete} className="hover:text-danger">
          <Trash2 className="size-4" aria-hidden="true" />
        </IconButton>
      </div>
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
      toast.show(t('channels.deleted'))
    },
  })

  const openNew = () => setEditing({ channel: null, key: Date.now() })
  const add = (
    <Button variant="primary" onClick={openNew} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('channels.add')}
    </Button>
  )

  return (
    <>
      <PageHeader title={t('channels.title')} lead={t('channels.lead')} actions={channels.data?.length ? add : null} />
      <Card className={cn('overflow-hidden')}>
        {channels.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        ) : channels.isError ? (
          <ErrorState error={channels.error} onRetry={() => channels.refetch()} />
        ) : channels.data.length === 0 ? (
          <EmptyState icon={Send} title={t('channels.emptyTitle')} body={t('channels.emptyBody')} action={add} />
        ) : (
          <ul className="divide-y divide-line">
            {channels.data.map((channel) => (
              <ChannelRow
                key={channel.id}
                channel={channel}
                smtpMissing={settings.data?.smtp_configured === false}
                onEdit={() => setEditing({ channel, key: Date.now() })}
                onDelete={() => {
                  remove.reset()
                  setDeleting(channel)
                }}
              />
            ))}
          </ul>
        )}
      </Card>

      {editing ? (
        <ChannelFormDialog key={editing.key} open channel={editing.channel} onClose={() => setEditing(null)} />
      ) : null}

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
