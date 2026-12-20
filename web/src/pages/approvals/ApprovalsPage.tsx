import { ShieldCheck } from 'lucide-react'
import { useApprovals } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useI18n } from '../../i18n/useI18n'
import type { ApprovalFilters } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Callout, EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { ApprovalList } from '../../components/approvals/ApprovalList'

function Requests({ status, title, empty }: { status: ApprovalFilters['status']; title: string; empty: string }) {
  const { t } = useI18n()
  const list = useApprovals({ status })
  return (
    <Panel id={`approvals-${status}`} title={title} icon={<ShieldCheck className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
      {list.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={2} />
        </LoadingRegion>
      ) : list.isError ? (
        <ErrorState error={list.error} onRetry={() => list.refetch()} />
      ) : list.data.length === 0 ? (
        <EmptyState compact icon={ShieldCheck} title={empty} className="px-4 py-3 sm:px-5" />
      ) : (
        <ApprovalList requests={list.data} />
      )}
    </Panel>
  )
}

/** Four-eyes approval: the requests of the caller's teams, pending then answered. */
export function ApprovalsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('approvals.title'))
  return (
    <>
      <PageHeader title={t('approvals.title')} lead={t('approvals.lead')} />
      <div className="space-y-5">
        <Requests status="pending" title={t('approvals.pending')} empty={t('approvals.nonePending')} />
        <Requests status="recent" title={t('approvals.recent')} empty={t('approvals.noneRecent')} />
        <Callout>{t('approvals.how')}</Callout>
      </div>
    </>
  )
}
