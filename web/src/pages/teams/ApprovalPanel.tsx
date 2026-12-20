import { useMutation, useQueryClient } from '@tanstack/react-query'
import { UserCheck } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Team } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Field, Select, Switch } from '../../components/ui/Form'
import { useToast } from '../../components/ui/toast-context'

/** How long a request may wait, in minutes: the server takes 5 to 1440. */
const TTLS = [15, 30, 60, 120, 240, 480, 1440]
const DEFAULT_TTL = 60

/** Four-eyes approval of a team: its admins turn it on and say how long a request waits. */
export function ApprovalPanel({ team }: { team: Team }) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const canManage = team.my_role === 'admin'
  const on = Boolean(team.require_approval)
  const ttl = team.approval_ttl_minutes ?? DEFAULT_TTL
  const save = useMutation({
    mutationFn: (settings: { require_approval: boolean; approval_ttl_minutes: number }) => api.setTeamApproval(team.id, settings),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      toast.show(saved.require_approval ? t('approvals.settingOn', { name: saved.name }) : t('approvals.settingOff', { name: saved.name }), 'success')
    },
    onError: (err) => toast.show(errorMessage(err, t), 'error'),
  })
  const ttlLabel = (minutes: number) => (minutes % 60 === 0 ? tn('approvals.hours', minutes / 60) : tn('approvals.minutes', minutes))
  return (
    <Panel
      id={`team-${team.id}-approval`}
      title={t('approvals.settingTitle')}
      icon={<UserCheck className="size-4" aria-hidden="true" />}
      actions={<Badge tone={on ? 'accent' : 'neutral'}>{on ? t('approvals.on') : t('approvals.off')}</Badge>}
    >
      {canManage ? (
        <div className="space-y-4">
          <Switch
            checked={on}
            disabled={save.isPending}
            onChange={(checked) => save.mutate({ require_approval: checked, approval_ttl_minutes: ttl })}
            label={t('approvals.settingLabel', { name: team.name })}
            description={t('approvals.settingHelp')}
          />
          <Field label={t('approvals.ttl')} help={t('approvals.ttlHelp')} className="max-w-60">
            <Select
              name="approval_ttl_minutes"
              value={String(ttl)}
              disabled={save.isPending}
              onChange={(event) => save.mutate({ require_approval: on, approval_ttl_minutes: Number(event.target.value) })}
            >
              {[...new Set([...TTLS, ttl])]
                .sort((a, b) => a - b)
                .map((minutes) => (
                  <option key={minutes} value={minutes}>
                    {ttlLabel(minutes)}
                  </option>
                ))}
            </Select>
          </Field>
        </div>
      ) : (
        <p className="text-sm text-fg-2">{on ? t('approvals.settingReadOn', { duration: ttlLabel(ttl) }) : t('approvals.settingHelp')}</p>
      )}
    </Panel>
  )
}
