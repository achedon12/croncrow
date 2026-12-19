import { Link } from 'react-router'
import { ExternalLink } from 'lucide-react'
import type { JobDetail } from '../../lib/types'
import { forgeName } from '../../lib/gitea'
import { useI18n } from '../../i18n/useI18n'
import { Detail, DetailList, Panel } from '../../components/ui/Card'
import { ForgejoMark, GiteaMark } from '../../components/ui/GiteaMark'

/** Where a Gitea or Forgejo job comes from: its repository and workflow file, linked to the forge. */
export function GiteaWorkflowPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const info = job.gitea
  const forge = forgeName(info?.flavour)
  const Mark = info?.flavour === 'forgejo' ? ForgejoMark : GiteaMark
  return (
    <Panel id="gitea-workflow" title={t('gitea.workflow')} icon={<Mark className="size-4" aria-hidden="true" />}>
      <DetailList className="sm:grid-cols-2">
        <Detail label={t('gitea.repository')} mono>
          {info ? (
            <Link to="/gitea" className="font-medium text-accent-text hover:underline">
              {info.repo || '—'}
            </Link>
          ) : (
            '—'
          )}
        </Detail>
        <Detail label={t('gitea.workflowFile')} mono wrap>
          {info?.file_url ? (
            <a href={info.file_url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-accent-text hover:underline">
              {info.path}
              <ExternalLink className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="sr-only">{t('gitea.opensNewTab', { forge })}</span>
            </a>
          ) : (
            (info?.path ?? job.source) || '—'
          )}
        </Detail>
      </DetailList>
      <p className="mt-4 text-xs leading-relaxed text-fg-3">{t('gitea.scheduleNote', { forge })}</p>
    </Panel>
  )
}
