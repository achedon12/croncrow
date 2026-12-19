import { useId, useState } from 'react'
import { Link } from 'react-router'
import { BookOpen, ChevronDown, ChevronUp } from 'lucide-react'
import { useJobRunbooks } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Incident } from '../../lib/types'
import { Markdown } from '../../components/markdown/Markdown'
import { RunbookMeta, TagRunbooks } from '../../components/runbooks/RunbookView'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'

/** The runbook of the incident's job (its own and its tags'), when it has one. */
export function IncidentRunbook({ incident }: { incident: Incident }) {
  const { t } = useI18n()
  const has = incident.has_runbook === true
  const runbooks = useJobRunbooks(incident.job_id, has)
  const [open, setOpen] = useState(true)
  const bodyId = useId()
  if (!has) return null
  const own = runbooks.data?.runbook ?? null
  return (
    <Panel
      id="runbook"
      title={t('runbooks.title')}
      icon={<BookOpen className="size-4" aria-hidden="true" />}
      bodyClassName={open ? undefined : 'hidden'}
      actions={
        <>
          <Link to={`/jobs/${incident.job_id}#runbook`} className="text-13 font-medium text-accent-text hover:underline">
            {t('runbooks.openOnJob')}
          </Link>
          <Button
            size="sm"
            variant="ghost"
            aria-expanded={open}
            aria-controls={bodyId}
            icon={open ? <ChevronUp className="size-4" aria-hidden="true" /> : <ChevronDown className="size-4" aria-hidden="true" />}
            onClick={() => setOpen((v) => !v)}
          >
            {open ? t('runbooks.hide') : t('runbooks.show')}
          </Button>
        </>
      }
    >
      <div id={bodyId} hidden={!open} className="space-y-4">
        {runbooks.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        ) : runbooks.isError ? (
          <ErrorState error={runbooks.error} onRetry={() => runbooks.refetch()} />
        ) : (
          <>
            {own ? (
              <div className="space-y-3">
                <Markdown source={own.body} />
                <RunbookMeta runbook={own} />
              </div>
            ) : null}
            <TagRunbooks list={runbooks.data.tags} />
          </>
        )}
      </div>
    </Panel>
  )
}
