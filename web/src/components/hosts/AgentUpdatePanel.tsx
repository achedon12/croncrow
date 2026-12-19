import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CircleAlert, CircleCheck, LoaderCircle, RefreshCw } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { AgentUpdateInfo, AgentUpdateState, Host } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { InlineError } from '../ui/States'
import { RelativeTime } from '../ui/RelativeTime'
import type { Tone } from '../ui/status'

const RUNNING: AgentUpdateState[] = ['pending', 'downloading', 'verifying', 'installing', 'restarting']

function stateTone(state: AgentUpdateState): Tone {
  if (state === 'done') return 'success'
  if (state === 'failed') return 'danger'
  return 'info'
}

/** Whether the panel has anything to say for this host. */
function relevant(info: AgentUpdateInfo, host: Host) {
  if (info.update) return true
  if (info.can_update) return true
  return Boolean(host.agent_outdated) && (info.reason === 'disabled' || info.reason === 'offline')
}

/**
 * The agent's self-update: an admin asks it to install the server's
 * version, and the agent's progress, which it reports with its heartbeats.
 */
export function AgentUpdatePanel({ host }: { host: Host }) {
  const { t } = useI18n()
  const isAdmin = useCan(host.team_id, 'admin')
  const queryClient = useQueryClient()
  const key = [...keys.host(host.id), 'agent-update'] as const
  const query = useQuery({
    queryKey: key,
    queryFn: () => api.agentUpdate(host.id),
    refetchInterval: (q) => (q.state.data?.update && RUNNING.includes(q.state.data.update.state) ? 5_000 : 30_000),
  })
  const request = useMutation({
    mutationFn: () => api.requestAgentUpdate(host.id),
    onSuccess: (info) => {
      queryClient.setQueryData(key, info)
    },
  })
  const info = query.data
  if (!info || !relevant(info, host)) return null
  const update = info.update
  const running = update ? RUNNING.includes(update.state) : false

  return (
    <Panel
      id="agent-update"
      title={t('agentUpdate.title')}
      icon={<RefreshCw className="size-4" aria-hidden="true" />}
      actions={
        isAdmin && info.can_update ? (
          <Button variant="primary" loading={request.isPending} onClick={() => request.mutate()} data-testid="agent-update-button">
            {t('agentUpdate.button', { version: info.target_version })}
          </Button>
        ) : undefined
      }
    >
      <div className="space-y-3 text-13">
        {update ? (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5" data-testid="agent-update-state">
            <Badge
              tone={stateTone(update.state)}
              icon={update.state === 'done' ? CircleCheck : update.state === 'failed' ? CircleAlert : LoaderCircle}
              spin={running}
            >
              {t(`agentUpdate.state.${update.state}`)}
            </Badge>
            <span className="text-fg-2">{t('agentUpdate.to', { version: update.version })}</span>
            {update.requested_at ? (
              <span className="text-fg-3">
                {update.requested_by ? t('agentUpdate.requestedBy', { user: update.requested_by }) + ' ' : null}
                <RelativeTime value={update.requested_at} />
              </span>
            ) : null}
          </div>
        ) : null}
        {update?.message ? <p className="break-words font-mono text-xs text-fg-2">{update.message}</p> : null}
        {info.can_update ? (
          <p className="text-fg-3">{t('agentUpdate.lead', { version: info.target_version })}</p>
        ) : info.reason === 'disabled' ? (
          <p className="text-fg-3">{t('agentUpdate.disabled')}</p>
        ) : info.reason === 'offline' ? (
          <p className="text-fg-3">{t('agentUpdate.offline')}</p>
        ) : null}
        {request.isError ? <InlineError>{errorMessage(request.error, t)}</InlineError> : null}
      </div>
    </Panel>
  )
}
