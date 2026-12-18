import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Award, RefreshCw } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Segmented } from '../../components/ui/Form'
import { CodeBox } from '../../components/ui/CodeBox'
import { InlineError } from '../../components/ui/States'

type Format = 'markdown' | 'html' | 'url'

/** The badge from this server, whatever its public address says. */
function preview(url: string) {
  try {
    return new URL(url).pathname
  } catch {
    return url
  }
}

/** The job's public status badge: off by default, a random address once on. */
export function BadgePanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [format, setFormat] = useState<Format>('markdown')
  const change = useMutation({
    mutationFn: (action: 'on' | 'off') => (action === 'on' ? api.enableBadge(job.id) : api.disableBadge(job.id)),
    onSuccess: (updated) => queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) => (old ? { ...old, badge_url: updated.badge_url } : updated)),
  })
  const url = job.badge_url
  const alt = `${job.label} status`
  const code = url ? { markdown: `![${alt}](${url})`, html: `<img src="${url}" alt="${alt}">`, url }[format] : ''
  return (
    <Panel
      id="badge"
      title={t('badge.title')}
      description={t('badge.lead')}
      icon={<Award className="size-4" aria-hidden="true" />}
      actions={
        url ? (
          <>
            <Button
              size="sm"
              variant="ghost"
              icon={<RefreshCw className="size-4" aria-hidden="true" />}
              loading={change.isPending && change.variables === 'on'}
              onClick={() => change.mutate('on')}
            >
              {t('badge.newUrl')}
            </Button>
            <Button size="sm" variant="danger-ghost" loading={change.isPending && change.variables === 'off'} onClick={() => change.mutate('off')}>
              {t('badge.turnOff')}
            </Button>
          </>
        ) : null
      }
      className="h-full"
    >
      {url ? (
        <div className="space-y-3">
          <img src={preview(url)} alt={alt} className="h-5" />
          <Segmented<Format>
            label={t('badge.format')}
            value={format}
            onChange={setFormat}
            size="sm"
            options={[
              { value: 'markdown', label: 'Markdown' },
              { value: 'html', label: 'HTML' },
              { value: 'url', label: 'URL' },
            ]}
          />
          <CodeBox text={code} prompt={false} testId="badge-code" />
          <p className="text-13 text-fg-3">{t('badge.public')}</p>
        </div>
      ) : (
        <div className="space-y-3">
          <p className="text-sm text-fg-2">{t('badge.offText')}</p>
          <Button size="sm" loading={change.isPending} onClick={() => change.mutate('on')}>
            {t('badge.turnOn')}
          </Button>
        </div>
      )}
      {change.isError ? (
        <div className="mt-3">
          <InlineError>{errorMessage(change.error, t)}</InlineError>
        </div>
      ) : null}
    </Panel>
  )
}
