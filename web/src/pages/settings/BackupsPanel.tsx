import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { DatabaseBackup, Download, Trash2 } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useBackups } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import type { Backup, Settings } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Select } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** Hours offered between scheduled backups; 0 is off. */
const INTERVALS = [0, 6, 12, 24, 48, 168] as const
const KEEP = { min: 1, max: 100 }

/** Scheduled and manual backups of the database, admins only. */
export function BackupsPanel({ settings }: { settings: Settings }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const backups = useBackups()
  const [keepError, setKeepError] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<Backup | null>(null)
  const interval = settings.backup_interval_hours ?? 24
  const intervals: number[] = INTERVALS.includes(interval as (typeof INTERVALS)[number]) ? [...INTERVALS] : [...INTERVALS, interval].sort((a, b) => a - b)

  const save = useMutation({
    mutationFn: api.updateSettings,
    onSuccess: (updated) => {
      queryClient.setQueryData(keys.settings, updated)
      toast.show(t('backups.saved'), 'success')
    },
  })
  const create = useMutation({
    mutationFn: api.createBackup,
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.backups })
      void queryClient.invalidateQueries({ queryKey: keys.settings })
      toast.show(t('backups.created'), 'success')
    },
  })
  const remove = useMutation({
    mutationFn: (name: string) => api.deleteBackup(name),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.backups })
      setDeleting(null)
      toast.show(t('backups.deleted'), 'success')
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const keep = Number(form.get('backup_keep'))
    if (!Number.isInteger(keep) || keep < KEEP.min || keep > KEEP.max) {
      setKeepError(t('settings.range', KEEP))
      event.currentTarget.querySelector<HTMLInputElement>('[name=backup_keep]')?.focus()
      return
    }
    setKeepError(null)
    save.mutate({ backup_interval_hours: Number(form.get('backup_interval_hours')), backup_keep: keep })
  }

  const createError =
    create.error instanceof ApiError && create.error.status === 409 ? t('backups.busy') : create.isError ? errorMessage(create.error, t) : null

  return (
    <Panel
      id="backups"
      title={t('backups.title')}
      description={t('backups.lead')}
      icon={<DatabaseBackup className="size-4" aria-hidden="true" />}
      actions={
        <Button size="sm" onClick={() => create.mutate()} loading={create.isPending} icon={<DatabaseBackup className="size-4" aria-hidden="true" />}>
          {t('backups.now')}
        </Button>
      }
    >
      <div className="space-y-5">
        <form onSubmit={submit} className="space-y-4" noValidate>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('backups.interval')} help={t('backups.intervalHelp')}>
              <Select name="backup_interval_hours" defaultValue={String(interval)}>
                {intervals.map((hours) => (
                  <option key={hours} value={hours}>
                    {hours === 0 ? t('backups.off') : tn('backups.everyHours', hours)}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t('backups.keep')} help={t('backups.keepHelp')} error={keepError}>
              <Input
                name="backup_keep"
                type="number"
                inputMode="numeric"
                min={KEEP.min}
                max={KEEP.max}
                defaultValue={settings.backup_keep ?? 3}
                className="tabular"
                autoComplete="off"
              />
            </Field>
          </div>
          <p className="text-xs leading-relaxed text-fg-3">
            {settings.backup_last_at ? t('backups.last', { when: f.dateTime(settings.backup_last_at) }) : t('backups.never')}{' '}
            {interval > 0 && settings.backup_next_at ? t('backups.next', { when: f.dateTime(settings.backup_next_at) }) : interval === 0 ? t('backups.scheduleOff') : null}
          </p>
          {settings.backup_error ? (
            <Callout tone="danger" role="alert">
              {t('backups.error', { error: settings.backup_error })}
            </Callout>
          ) : null}
          {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
          <div className="flex justify-end">
            <Button type="submit" variant="primary" loading={save.isPending}>
              {save.isPending ? t('common.saving') : t('common.save')}
            </Button>
          </div>
        </form>

        <Callout tone="warning">{t('backups.secrets')}</Callout>
        {createError ? <InlineError>{createError}</InlineError> : null}

        <div className="overflow-hidden rounded-lg border border-border">
          {backups.isPending ? (
            <LoadingRegion label={t('common.loading')}>
              <SkeletonRows rows={3} />
            </LoadingRegion>
          ) : backups.isError ? (
            <ErrorState error={backups.error} onRetry={() => backups.refetch()} />
          ) : backups.data.length === 0 ? (
            <EmptyState compact icon={DatabaseBackup} title={t('backups.empty')} className="px-3" />
          ) : (
            <ul className="divide-y divide-border" aria-label={t('backups.list')}>
              {backups.data.map((backup) => (
                <li key={backup.name} className="flex items-center gap-3 px-3 py-2.5 sm:px-4">
                  <div className="min-w-0 flex-1">
                    <p className="truncate font-mono text-[0.8125rem] text-fg" translate="no">
                      {backup.name}
                    </p>
                    <p className="mt-0.5 text-xs text-fg-3">
                      {f.bytes(backup.size)} · <RelativeTime value={backup.created_at} />
                    </p>
                  </div>
                  <a
                    href={api.backupUrl(backup.name)}
                    download={backup.name}
                    className="inline-flex h-8 items-center gap-1.5 rounded-lg px-2.5 text-13 font-medium text-fg-2 transition-colors duration-150 hover:bg-surface-2 hover:text-fg pointer-coarse:min-h-11"
                    aria-label={t('backups.download', { name: backup.name })}
                  >
                    <Download className="size-4" aria-hidden="true" />
                    <span className="hidden sm:inline">{t('backups.downloadShort')}</span>
                  </a>
                  <IconButton
                    label={t('backups.delete', { name: backup.name })}
                    size="sm"
                    onClick={() => {
                      remove.reset()
                      setDeleting(backup)
                    }}
                    className="hover:bg-danger-soft hover:text-danger"
                  >
                    <Trash2 className="size-4" aria-hidden="true" />
                  </IconButton>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
      <ConfirmDialog
        open={deleting !== null}
        title={t('backups.deleteTitle')}
        body={t('backups.deleteBody', { name: deleting?.name ?? '' })}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.name)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}
