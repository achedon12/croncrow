import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { ArrowUpCircle, Cpu, Plus, Server, ServerOff, Terminal } from 'lucide-react'
import { useHosts } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { cn } from '../lib/cn'
import { useI18n } from '../i18n/useI18n'
import type { Host } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { Badge, HostStatusBadge } from '../components/ui/Badge'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, Skeleton } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { Button, ButtonLink } from '../components/ui/Button'
import { TagChips } from '../components/tags/TagChips'
import { useCanAny } from '../lib/session'
import { SshBadge } from './ssh/SshBadge'
import { SshHostForm } from './ssh/SshHostForm'

/** Job health of a host as a three-part bar: failing, missed, fine. */
function JobBar({ host }: { host: Host }) {
  const failing = host.failing_count
  const missed = host.missed_count ?? 0
  const total = Math.max(1, host.job_count)
  const fine = Math.max(0, host.job_count - failing - missed)
  return (
    <div aria-hidden="true" className="flex h-1.5 gap-[2px] overflow-hidden rounded-full bg-surface-2">
      {failing ? <span className="bg-danger" style={{ width: `${(failing / total) * 100}%` }} /> : null}
      {missed ? <span className="bg-warning" style={{ width: `${(missed / total) * 100}%` }} /> : null}
      {fine ? <span className="bg-success/70" style={{ width: `${(fine / total) * 100}%` }} /> : null}
    </div>
  )
}

function HostCard({ host }: { host: Host }) {
  const { t, tn } = useI18n()
  const offline = host.status === 'offline'
  const Icon = offline ? ServerOff : Server
  return (
    <li
      className={cn(
        'group relative flex flex-col rounded-xl border bg-surface p-4 shadow-xs transition-[border-color,box-shadow] duration-150 hover:shadow-sm sm:p-5',
        offline ? 'border-danger/35' : 'border-border hover:border-border-strong',
      )}
    >
      <div className="flex items-start gap-3">
        <span className={cn('grid size-10 shrink-0 place-items-center rounded-lg', offline ? 'bg-danger-soft text-danger' : 'bg-surface-2 text-fg-2')}>
          <Icon className="size-5" aria-hidden="true" />
        </span>
        <div className="min-w-0 flex-1">
          <Link data-shortcut-item="" to={`/hosts/${host.id}`} className="block truncate text-[0.9375rem] font-semibold text-fg after:absolute after:inset-0 group-hover:underline" translate="no">
            {host.hostname}
          </Link>
          <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-xs text-fg-3">
            <span className="truncate">{host.os || '—'}</span>
            <span aria-hidden="true" className="h-3 w-px shrink-0 bg-border-strong" />
            <Cpu className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="shrink-0 font-mono">{host.arch}</span>
          </p>
          {host.ssh ? <SshBadge className="mt-2" /> : null}
          <TagChips tags={host.tags} link className="mt-2" />
        </div>
        <HostStatusBadge status={host.status} />
      </div>

      <div className="mt-5">
        <div className="flex items-baseline justify-between gap-3 text-13">
          <span className="tabular font-medium text-fg">{tn('hosts.jobCount', host.job_count)}</span>
          <span className="tabular flex gap-2.5 text-xs">
            {host.failing_count ? <span className="text-danger">{tn('hosts.failingCount', host.failing_count)}</span> : null}
            {host.missed_count ? <span className="text-warning">{tn('hosts.missedCount', host.missed_count)}</span> : null}
            {!host.failing_count && !host.missed_count && host.job_count ? <span className="text-success">{t('hosts.allFine')}</span> : null}
          </span>
        </div>
        <div className="mt-2">
          <JobBar host={host} />
        </div>
      </div>

      <dl className="mt-4 grid grid-cols-2 gap-3 border-t border-border pt-3.5 text-xs">
        <div className="min-w-0">
          <dt className="text-fg-3">{t('hosts.lastSeen')}</dt>
          <dd className={cn('mt-0.5 truncate', offline ? 'font-medium text-danger' : 'text-fg-2')}>
            {host.last_seen_at ? <RelativeTime value={host.last_seen_at} /> : t('common.never')}
          </dd>
        </div>
        <div className="min-w-0 text-right">
          <dt className="text-fg-3">{t('hosts.agent')}</dt>
          <dd className="mt-0.5 flex items-center justify-end gap-1.5 truncate font-mono text-fg-2">
            {host.agent_outdated ? (
              <Badge tone="warning" icon={ArrowUpCircle} className="relative z-10 font-sans">
                {t('hosts.outdated')}
              </Badge>
            ) : null}
            {host.ssh ? <span className="font-sans">{t('ssh.short')}</span> : host.agent_version || '—'}
          </dd>
        </div>
      </dl>
    </li>
  )
}

export function HostsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('hosts.title'))
  const hosts = useHosts()
  const isAdmin = useCanAny('admin')
  const navigate = useNavigate()
  const [addingSsh, setAddingSsh] = useState(0)
  const sorted = hosts.data
    ? [...hosts.data].sort((a, b) => (a.status === b.status ? a.hostname.localeCompare(b.hostname) : a.status === 'offline' ? -1 : 1))
    : []
  const offline = sorted.filter((h) => h.status === 'offline').length

  return (
    <>
      <PageHeader
        title={t('hosts.title')}
        lead={hosts.data?.length ? `${tn('hosts.count', sorted.length)}${offline ? ` · ${tn('health.offline', offline)}` : ''}` : t('hosts.lead')}
        actions={
          <>
            {isAdmin ? (
              <Button icon={<Terminal className="size-4" aria-hidden="true" />} onClick={() => setAddingSsh(Date.now())}>
                {t('ssh.add')}
              </Button>
            ) : null}
            <ButtonLink to="/agents?create=1" icon={<Plus className="size-4" aria-hidden="true" />}>
              {t('hosts.emptyAction')}
            </ButtonLink>
          </>
        }
      />
      {addingSsh ? (
        <SshHostForm key={addingSsh} open onClose={() => setAddingSsh(0)} onSaved={(host) => navigate(`/hosts/${host.id}`)} />
      ) : null}
      {hosts.isPending ? (
        <LoadingRegion label={t('common.loading')} className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-52 rounded-xl" />
          ))}
        </LoadingRegion>
      ) : hosts.isError ? (
        <Card>
          <ErrorState error={hosts.error} onRetry={() => hosts.refetch()} />
        </Card>
      ) : sorted.length === 0 ? (
        <Card>
          <EmptyState
            icon={Server}
            title={t('hosts.emptyTitle')}
            body={t('hosts.emptyBody')}
            action={
              <ButtonLink to="/agents?create=1" variant="primary" icon={<Plus className="size-4" aria-hidden="true" />}>
                {t('hosts.emptyAction')}
              </ButtonLink>
            }
          />
        </Card>
      ) : (
        <ul className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3 3xl:grid-cols-4">
          {sorted.map((host) => (
            <HostCard key={host.id} host={host} />
          ))}
        </ul>
      )}
    </>
  )
}
