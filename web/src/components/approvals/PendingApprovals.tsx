import { ShieldCheck } from 'lucide-react'
import { useApprovals } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../ui/Card'
import { ApprovalList } from './ApprovalList'

/** The requests waiting for approval on a job or a host, on its page. */
export function PendingApprovals({ target }: { target: { job: number } | { host: number } }) {
  const { t } = useI18n()
  const list = useApprovals({ ...target, status: 'pending' })
  if (!list.data?.length) return null
  return (
    <Panel id="pending-approvals" title={t('approvals.pendingHere')} icon={<ShieldCheck className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
      <ApprovalList requests={list.data} showTarget={false} />
    </Panel>
  )
}
