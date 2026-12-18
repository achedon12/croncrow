import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChartColumn } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useStats } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { Panel } from '../../components/ui/Card'
import { Switch } from '../../components/ui/Form'
import { CodeBox } from '../../components/ui/CodeBox'
import { ErrorState, InlineError } from '../../components/ui/States'
import { Skeleton } from '../../components/ui/Skeleton'

/** Anonymous statistics: the switch, and the exact request, as last sent. */
export function StatsPanel() {
  const { t } = useI18n()
  const f = useFormat()
  const queryClient = useQueryClient()
  const stats = useStats()
  const toggle = useMutation({ mutationFn: (enabled: boolean) => api.setStats(enabled), onSuccess: (state) => queryClient.setQueryData(keys.stats, state) })
  const data = stats.data
  const shown = data?.last?.body ?? data?.body
  const request = data && shown ? `POST ${data.url}\nContent-Type: application/json\nUser-Agent: ${data.user_agent}\n\n${JSON.stringify(shown, null, 2)}` : null
  return (
    <Panel id="stats" title={t('stats.title')} description={t('stats.lead')} icon={<ChartColumn className="size-4" aria-hidden="true" />}>
      {stats.isPending ? (
        <Skeleton className="h-24" />
      ) : stats.isError ? (
        <ErrorState error={stats.error} onRetry={() => stats.refetch()} />
      ) : (
        <div className="space-y-4">
          <Switch
            checked={data!.enabled}
            onChange={(enabled) => toggle.mutate(enabled)}
            disabled={toggle.isPending || data!.source === 'env'}
            label={t('stats.share')}
            description={data!.source === 'env' ? t('stats.fromEnv') : t('stats.what')}
          />
          {toggle.isError ? <InlineError>{errorMessage(toggle.error, t)}</InlineError> : null}
          {request ? (
            <div>
              <h3 className="mb-1.5 text-13 font-medium text-fg">{data!.last ? t('stats.lastSent', { time: f.shortDateTime(data!.last.at) }) : t('stats.nextBody')}</h3>
              <CodeBox text={request} prompt={false} testId="stats-body" />
            </div>
          ) : (
            <p className="text-13 text-fg-3">{t('stats.off')}</p>
          )}
        </div>
      )}
    </Panel>
  )
}
