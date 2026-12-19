import { Link } from 'react-router'
import { Stethoscope } from 'lucide-react'
import { useJobHygiene } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { Panel } from '../ui/Card'
import { HygieneFindingView } from './HygieneFindingView'

/** The crontab hygiene findings of a crontab line or an anacron entry, ignored ones included. */
export function JobHygienePanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const checked = (job.type === 'cron' || job.type === 'anacron') && !job.removed
  const hygiene = useJobHygiene(job.id, checked)
  if (!checked || !hygiene.isSuccess || !hygiene.data.checked) return null
  const { items, skipped } = hygiene.data
  return (
    <Panel
      id="hygiene"
      title={t('hygiene.jobPanel')}
      icon={<Stethoscope className="size-4" aria-hidden="true" />}
      actions={
        <Link to="/jobs/hygiene" className="text-13 text-fg-3 hover:text-fg hover:underline">
          {t('hygiene.allFindings')}
        </Link>
      }
      bodyClassName={items.length ? 'p-0 sm:p-0' : undefined}
    >
      {items.length ? (
        <div className="divide-y divide-border">
          {items.map((item) => (
            <HygieneFindingView key={item.check} finding={item} showJob={false} />
          ))}
        </div>
      ) : (
        <p className="text-sm text-fg-2">{t('hygiene.jobClean')}</p>
      )}
      {skipped.includes('path') ? <p className={items.length ? 'border-t border-border px-4 py-3 text-13 text-fg-3 sm:px-5' : 'mt-2 text-13 text-fg-3'}>{t('hygiene.jobPathUnknown')}</p> : null}
    </Panel>
  )
}
