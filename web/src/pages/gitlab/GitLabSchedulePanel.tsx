import { Link } from 'react-router'
import { ExternalLink } from 'lucide-react'
import type { JobDetail } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { Detail, DetailList, Panel } from '../../components/ui/Card'
import { GitLabMark } from '../../components/ui/GitLabMark'

/** Where a GitLab job comes from: its project and pipeline schedule, linked to GitLab. */
export function GitLabSchedulePanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const info = job.gitlab
  return (
    <Panel id="gitlab-schedule" title={t('gitlab.schedule')} icon={<GitLabMark className="size-4" aria-hidden="true" />}>
      <DetailList className="sm:grid-cols-2">
        <Detail label={t('gitlab.project')} mono>
          {info ? (
            <Link to="/gitlab" className="font-medium text-accent-text hover:underline">
              {info.project || '—'}
            </Link>
          ) : (
            '—'
          )}
        </Detail>
        <Detail label={t('gitlab.ref')} mono wrap>
          {(info?.ref ?? job.source) || '—'}
        </Detail>
        {info?.schedule_url ? (
          <Detail label={t('gitlab.schedules')}>
            <a href={info.schedule_url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-accent-text hover:underline">
              #{info.schedule_id}
              <ExternalLink className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="sr-only">{t('gitlab.opensNewTab')}</span>
            </a>
          </Detail>
        ) : null}
      </DetailList>
      <p className="mt-4 text-xs leading-relaxed text-fg-3">{t('gitlab.scheduleNote')}</p>
    </Panel>
  )
}
