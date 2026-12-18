import { Link } from 'react-router'
import { Plus, Server } from 'lucide-react'
import { useHosts } from '../lib/queries'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useI18n } from '../i18n/useI18n'
import type { Host } from '../lib/types'
import { PageHeader } from '../components/ui/PageHeader'
import { Card } from '../components/ui/Card'
import { HostStatusBadge } from '../components/ui/Badge'
import { EmptyState, ErrorState } from '../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../components/ui/Skeleton'
import { RelativeTime } from '../components/ui/RelativeTime'
import { ButtonLink } from '../components/ui/Button'

function JobCounts({ host }: { host: Host }) {
  const { tn } = useI18n()
  return (
    <span className="tabular-nums">
      <span className="text-fg">{tn('hosts.jobCount', host.job_count)}</span>
      {host.failing_count > 0 ? (
        <span className="text-danger"> · {tn('hosts.failingCount', host.failing_count)}</span>
      ) : null}
      {host.missed_count ? <span className="text-warn"> · {tn('hosts.missedCount', host.missed_count)}</span> : null}
    </span>
  )
}

function LastSeen({ host }: { host: Host }) {
  const { t } = useI18n()
  return host.last_seen_at ? <RelativeTime value={host.last_seen_at} /> : <span>{t('common.never')}</span>
}

function HostTable({ hosts }: { hosts: Host[] }) {
  const { t } = useI18n()
  return (
    <table className="hidden w-full text-left text-sm md:table">
      <thead className="border-b border-line text-xs font-medium uppercase tracking-wide text-muted">
        <tr>
          <th scope="col" className="w-[36%] px-5 py-3 font-medium">
            {t('hosts.hostname')}
          </th>
          <th scope="col" className="w-32 px-3 py-3 font-medium">
            {t('hosts.status')}
          </th>
          <th scope="col" className="px-3 py-3 font-medium">
            {t('hosts.jobs')}
          </th>
          <th scope="col" className="w-24 px-3 py-3 font-medium">
            {t('hosts.agent')}
          </th>
          <th scope="col" className="w-36 px-5 py-3 text-right font-medium">
            {t('hosts.lastSeen')}
          </th>
        </tr>
      </thead>
      <tbody className="divide-y divide-line">
        {hosts.map((host) => (
          <tr key={host.id} className="relative hover:bg-subtle/50">
            <td className="max-w-0 px-5 py-3.5">
              <Link
                to={`/hosts/${host.id}`}
                className="block truncate font-medium text-fg after:absolute after:inset-0 hover:underline"
                translate="no"
              >
                {host.hostname}
              </Link>
              <p className="mt-0.5 truncate text-muted">
                {host.os} · {host.arch}
              </p>
            </td>
            <td className="px-3 py-3.5">
              <HostStatusBadge status={host.status} />
            </td>
            <td className="whitespace-nowrap px-3 py-3.5">
              <JobCounts host={host} />
            </td>
            <td className="whitespace-nowrap px-3 py-3.5 font-mono text-[0.8125rem] text-muted">{host.agent_version}</td>
            <td className="whitespace-nowrap px-5 py-3.5 text-right text-muted">
              <LastSeen host={host} />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function HostCards({ hosts }: { hosts: Host[] }) {
  return (
    <ul className="divide-y divide-line md:hidden">
      {hosts.map((host) => (
        <li key={host.id} className="relative px-4 py-3.5 hover:bg-subtle/50">
          <div className="flex items-start justify-between gap-3">
            <div className="min-w-0">
              <Link
                to={`/hosts/${host.id}`}
                className="block truncate font-medium text-fg after:absolute after:inset-0"
                translate="no"
              >
                {host.hostname}
              </Link>
              <p className="mt-0.5 truncate text-sm text-muted">
                {host.os} · {host.arch}
              </p>
            </div>
            <HostStatusBadge status={host.status} />
          </div>
          <div className="mt-2 flex items-center justify-between gap-3 text-sm text-muted">
            <JobCounts host={host} />
            <LastSeen host={host} />
          </div>
        </li>
      ))}
    </ul>
  )
}

export function HostsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('hosts.title'))
  const hosts = useHosts()
  const sorted = hosts.data
    ? [...hosts.data].sort((a, b) =>
        a.status === b.status ? a.hostname.localeCompare(b.hostname) : a.status === 'offline' ? -1 : 1,
      )
    : []

  return (
    <>
      <PageHeader
        title={t('hosts.title')}
        lead={t('hosts.lead')}
        actions={
          <ButtonLink to="/agents" icon={<Plus className="size-4" aria-hidden="true" />}>
            {t('hosts.emptyAction')}
          </ButtonLink>
        }
      />
      <Card className="overflow-hidden">
        {hosts.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        ) : hosts.isError ? (
          <ErrorState error={hosts.error} onRetry={() => hosts.refetch()} />
        ) : sorted.length === 0 ? (
          <EmptyState
            icon={Server}
            title={t('hosts.emptyTitle')}
            body={t('hosts.emptyBody')}
            action={
              <ButtonLink to="/agents" variant="primary" icon={<Plus className="size-4" aria-hidden="true" />}>
                {t('hosts.emptyAction')}
              </ButtonLink>
            }
          />
        ) : (
          <>
            <HostTable hosts={sorted} />
            <HostCards hosts={sorted} />
          </>
        )}
      </Card>
    </>
  )
}
