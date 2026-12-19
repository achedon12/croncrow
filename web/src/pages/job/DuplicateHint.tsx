import { Link } from 'react-router'
import { Copy } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { useDuplicates } from '../../lib/queries'
import type { JobType } from '../../lib/types'

/** The job types compared for duplicates across hosts, as the server does. */
const COMPARED: JobType[] = ['cron', 'anacron', 'run-parts', 'timer']

/** "Also on 2 other hosts" in the job's header when the same command runs on the same schedule elsewhere. */
export function DuplicateHint({ job }: { job: { id: number; type: JobType; removed?: boolean } }) {
  const { tn } = useI18n()
  const compared = COMPARED.includes(job.type) && !job.removed
  const duplicates = useDuplicates(false, job.id, compared)
  const group = duplicates.data?.items[0]
  if (!compared || !group) return null
  return (
    <Link to="/jobs/duplicates" className="inline-flex items-center gap-1.5 text-13 text-warning hover:underline">
      <Copy className="size-3.5" aria-hidden="true" />
      {tn('duplicates.alsoOn', group.hosts - 1)}
    </Link>
  )
}
