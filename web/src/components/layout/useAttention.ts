import { useApprovals, useOverview } from '../../lib/queries'
import { atLeast, teamRoleIn, useSession } from '../../lib/session'

/** Counts shown next to the navigation: jobs failing or missed, hosts offline, requests the signed-in user may answer. */
export function useAttention(enabled = true): { jobs: number; hosts: number; approvals: number } {
  const overview = useOverview(enabled)
  const approvals = useApprovals({ status: 'pending' }, enabled)
  const session = useSession().data
  const data = overview.data
  return {
    jobs: data ? data.jobs.failing + data.jobs.missed : 0,
    hosts: data ? data.hosts.offline : 0,
    approvals: approvals.data?.filter((a) => !a.mine && atLeast(teamRoleIn(session, a.team_id), 'editor')).length ?? 0,
  }
}
