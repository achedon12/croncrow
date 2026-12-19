import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Users } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useCan, useTeamsWith } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { Host } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Button } from '../ui/Button'
import { Field, FieldActions, Select } from '../ui/Form'
import { useToast } from '../ui/toast-context'
import { useTeamName } from '../../lib/teams'

/**
 * The host's team, which its jobs belong to (but those moved to another
 * team). Admins of its team move it to another team they administer.
 */
export function HostTeamPanel({ host }: { host: Host }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const teamName = useTeamName()
  const canMove = useCan(host.team_id, 'admin')
  const teams = useTeamsWith('admin')
  const [to, setTo] = useState(String(host.team_id ?? ''))
  const move = useMutation({
    mutationFn: () => api.updateHost(host.id, { team_id: Number(to) }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.hosts })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      toast.show(t('teams.moved', { team: teamName(Number(to)) }), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  if (host.team_id === undefined) return null
  return (
    <Panel id="host-team" title={t('teams.team')} description={t('teams.hostLead')} icon={<Users className="size-4" aria-hidden="true" />}>
      {canMove && teams.length > 1 ? (
        <div className="flex flex-wrap items-start gap-3">
          <Field label={t('teams.move')} help={t('teams.hostMoveHelp')} className="min-w-48 flex-1">
            <Select name="team" value={to} onChange={(event) => setTo(event.target.value)}>
              {teams.map((team) => (
                <option key={team.id} value={team.id}>
                  {team.name}
                </option>
              ))}
            </Select>
          </Field>
          <FieldActions>
            <Button onClick={() => move.mutate()} loading={move.isPending} disabled={to === String(host.team_id)}>
              {t('teams.moveAction')}
            </Button>
          </FieldActions>
        </div>
      ) : (
        <p className="text-sm text-fg" translate="no">
          {teamName(host.team_id) || '—'}
        </p>
      )}
    </Panel>
  )
}
