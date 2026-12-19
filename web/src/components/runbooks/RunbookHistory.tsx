import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { History, RotateCcw } from 'lucide-react'
import { api } from '../../lib/api'
import { keys } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import type { RunbookVersion } from '../../lib/types'
import { Markdown } from '../markdown/Markdown'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { Dialog } from '../ui/Dialog'
import { EmptyState, ErrorState } from '../ui/States'
import { LoadingRegion, SkeletonRows } from '../ui/Skeleton'
import { RelativeTime } from '../ui/RelativeTime'

interface RunbookHistoryProps {
  /** Whose runbook: a job's or a tag's. */
  of: { job?: number; tag?: string }
  /** The version shown now (0: none). */
  current: number
  /** Restores a version (saved again as a new one); left out for readers. */
  onRestore?: (version: RunbookVersion) => void
  restoring?: boolean
}

/** The saved versions of a runbook, newest first: view one, restore one. */
export function RunbookHistory({ of, current, onRestore, restoring }: RunbookHistoryProps) {
  const { t } = useI18n()
  const f = useFormat()
  const versions = useQuery({
    queryKey: keys.runbookVersions(of),
    queryFn: () => (of.tag ? api.tagRunbookVersions(of.tag) : api.jobRunbookVersions(of.job ?? 0)),
  })
  const [viewing, setViewing] = useState<RunbookVersion | null>(null)
  const restorable = (v: RunbookVersion) => onRestore !== undefined && v.body !== '' && v.version !== current
  if (versions.isPending) {
    return (
      <LoadingRegion label={t('common.loading')}>
        <SkeletonRows rows={2} />
      </LoadingRegion>
    )
  }
  if (versions.isError) return <ErrorState error={versions.error} onRetry={() => versions.refetch()} />
  const list = versions.data
  return (
    <section aria-label={t('runbooks.versionsTitle')} className="rounded-lg border border-border">
      {list.length === 0 ? (
        <EmptyState compact icon={History} title={t('runbooks.noVersions')} className="px-4 py-3" />
      ) : (
        <ol className="divide-y divide-border">
          {list.map((v) => (
            <li key={v.version} className="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5" aria-label={t('runbooks.version', { version: v.version })}>
              <span className="text-sm font-medium text-fg">{t('runbooks.version', { version: v.version })}</span>
              {v.version === current ? <Badge tone="accent">{t('runbooks.current')}</Badge> : null}
              {v.body === '' ? <Badge tone="neutral">{t('runbooks.versionDeleted')}</Badge> : null}
              <span className="min-w-0 flex-1 truncate text-13 text-fg-3">
                <span title={f.dateTime(v.saved_at)}>
                  <RelativeTime value={v.saved_at} />
                </span>
                {v.email ? (
                  <>
                    {' · '}
                    <span translate="no">{v.email}</span>
                  </>
                ) : null}
              </span>
              {v.body !== '' ? (
                <Button size="xs" variant="ghost" onClick={() => setViewing(v)} aria-label={t('runbooks.viewVersion', { version: v.version })}>
                  {t('runbooks.view')}
                </Button>
              ) : null}
              {restorable(v) ? (
                <Button
                  size="xs"
                  icon={<RotateCcw className="size-3.5" aria-hidden="true" />}
                  loading={restoring}
                  onClick={() => onRestore?.(v)}
                  aria-label={t('runbooks.restoreVersion', { version: v.version })}
                >
                  {t('runbooks.restore')}
                </Button>
              ) : null}
            </li>
          ))}
        </ol>
      )}
      <Dialog
        open={viewing !== null}
        onClose={() => setViewing(null)}
        title={t('runbooks.version', { version: viewing?.version ?? 0 })}
        description={viewing?.email ? `${f.dateTime(viewing.saved_at)} · ${viewing.email}` : viewing ? f.dateTime(viewing.saved_at) : undefined}
        size="lg"
        footer={
          <>
            {viewing && restorable(viewing) ? (
              <Button
                variant="primary"
                icon={<RotateCcw className="size-4" aria-hidden="true" />}
                loading={restoring}
                onClick={() => {
                  onRestore?.(viewing)
                  setViewing(null)
                }}
              >
                {t('runbooks.restore')}
              </Button>
            ) : null}
            <Button onClick={() => setViewing(null)}>{t('common.close')}</Button>
          </>
        }
      >
        {viewing ? <Markdown source={viewing.body} /> : null}
      </Dialog>
    </section>
  )
}
