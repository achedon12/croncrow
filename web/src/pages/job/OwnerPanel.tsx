import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { UserRoundCheck } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useTeamMembers } from '../../lib/queries'
import { useCan, useTeamsWith } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail, JobSettingsInput } from '../../lib/types'
import { Panel, Detail, DetailList } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, FieldActions, Select } from '../../components/ui/Form'
import { useToast } from '../../components/ui/toast-context'
import { useTeamName } from '../../lib/teams'

/** An owner as a select value: "", "user:<id>" or "team:<id>". */
function ownerValue(job: JobDetail): string {
  const o = job.owner
  if (!o || o.tag) return ''
  if (o.user_id) return `user:${o.user_id}`
  if (o.team_id) return `team:${o.team_id}`
  return ''
}

/**
 * The job's team and owner: who answers for it, whose channels and
 * preferences its alerts reach first. Editors of its team set the owner,
 * admins of its team move it to another of their teams.
 */
export function OwnerPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const team = job.team_id
  const canEdit = useCan(team, 'editor')
  const canMove = useCan(team, 'admin')
  const adminTeams = useTeamsWith('admin')
  const teamName = useTeamName()
  const members = useTeamMembers(team ?? 0, canEdit && team !== undefined)
  const [owner, setOwner] = useState(ownerValue(job))
  const [moveTo, setMoveTo] = useState(String(team ?? ''))
  const save = useMutation({
    mutationFn: (body: JobSettingsInput) => api.updateJob(job.id, body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.job(job.id) })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      toast.show(t('job.settingsSaved'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const submitOwner = () => {
    const [kind, id] = owner.split(':')
    save.mutate({ owner: kind === 'user' ? { user_id: Number(id) } : kind === 'team' ? { team_id: Number(id) } : null })
  }
  const o = job.owner
  const shown = !o ? t('owners.none') : o.team_id ? t('owners.teamOwner', { team: o.team_name || teamName(o.team_id) }) : (o.email ?? '')
  return (
    <Panel id="owner" title={t('owners.title')} description={t('owners.lead')} icon={<UserRoundCheck className="size-4" aria-hidden="true" />}>
      <DetailList>
        <Detail label={t('teams.team')}>{teamName(team) || '—'}</Detail>
        <Detail label={t('owners.owner')}>
          <span translate="no">{shown}</span>
          {o?.tag ? <span className="block text-xs text-fg-3">{t('owners.fromTag', { tag: o.tag })}</span> : null}
        </Detail>
      </DetailList>
      {canEdit ? (
        <div className="mt-4 space-y-4 border-t border-border pt-4">
          <div className="flex flex-wrap items-start gap-3">
            <Field label={t('owners.set')} help={t('owners.setHelp')} className="min-w-48 flex-1">
              <Select name="owner" value={owner} onChange={(event) => setOwner(event.target.value)}>
                <option value="">{t('owners.none')}</option>
                {team !== undefined ? <option value={`team:${team}`}>{t('owners.teamOwner', { team: teamName(team) })}</option> : null}
                {(members.data ?? []).map((m) => (
                  <option key={m.user_id} value={`user:${m.user_id}`}>
                    {m.email}
                  </option>
                ))}
              </Select>
            </Field>
            <FieldActions>
              <Button onClick={submitOwner} loading={save.isPending} disabled={owner === ownerValue(job)}>
                {t('common.save')}
              </Button>
            </FieldActions>
          </div>
          {canMove && adminTeams.length > 1 ? (
            <div className="flex flex-wrap items-start gap-3">
              <Field label={t('teams.move')} help={job.own_team ? t('teams.moveOwnHelp') : t('teams.moveHelp')} className="min-w-48 flex-1">
                <Select name="team" value={moveTo} onChange={(event) => setMoveTo(event.target.value)}>
                  {adminTeams.map((tm) => (
                    <option key={tm.id} value={tm.id}>
                      {tm.name}
                    </option>
                  ))}
                </Select>
              </Field>
              <FieldActions>
                <Button onClick={() => save.mutate({ team_id: Number(moveTo) })} loading={save.isPending} disabled={moveTo === String(team)}>
                  {t('teams.moveAction')}
                </Button>
                {job.own_team && job.type !== 'push' ? (
                  <Button variant="ghost" onClick={() => save.mutate({ team_id: null })} loading={save.isPending}>
                    {t('teams.backToHost')}
                  </Button>
                ) : null}
              </FieldActions>
            </div>
          ) : null}
        </div>
      ) : null}
    </Panel>
  )
}
