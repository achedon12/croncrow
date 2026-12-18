import { useOverview } from '../../lib/queries'

/** Counts shown next to the navigation: jobs failing or missed, hosts offline. */
export function useAttention(enabled = true): { jobs: number; hosts: number } {
  const overview = useOverview(enabled)
  const data = overview.data
  return { jobs: data ? data.jobs.failing + data.jobs.missed : 0, hosts: data ? data.hosts.offline : 0 }
}
