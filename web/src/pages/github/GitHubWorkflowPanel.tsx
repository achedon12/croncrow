import { Link } from 'react-router'
import { ExternalLink } from 'lucide-react'
import type { JobDetail } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { Detail, DetailList, Panel } from '../../components/ui/Card'
import { GitHubMark } from '../../components/ui/GitHubMark'

/** Where a GitHub job comes from: its repository and workflow file, linked to GitHub. */
export function GitHubWorkflowPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const info = job.github
  return (
    <Panel id="github-workflow" title={t('github.workflow')} icon={<GitHubMark className="size-4" aria-hidden="true" />}>
      <DetailList className="sm:grid-cols-2">
        <Detail label={t('github.repository')} mono>
          {info ? (
            <Link to="/github" className="font-medium text-accent-text hover:underline">
              {info.repository || '—'}
            </Link>
          ) : (
            '—'
          )}
        </Detail>
        <Detail label={t('github.workflowFile')} mono wrap>
          {info?.workflow_url ? (
            <a href={info.workflow_url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-accent-text hover:underline">
              {info.path}
              <ExternalLink className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="sr-only">{t('github.opensNewTab')}</span>
            </a>
          ) : (
            (info?.path ?? job.source) || '—'
          )}
        </Detail>
      </DetailList>
      <p className="mt-4 text-xs leading-relaxed text-fg-3">{t('github.scheduleNote')}</p>
    </Panel>
  )
}
