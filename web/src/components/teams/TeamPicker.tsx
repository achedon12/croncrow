import { useEffect } from 'react'
import { useI18n } from '../../i18n/useI18n'
import { useIsAdmin, useTeamsWith } from '../../lib/session'
import { EVERY_TEAM } from '../../lib/teams'
import type { TeamRole } from '../../lib/types'
import { Field, Select } from '../ui/Form'


/**
 * The team something new goes to, among the teams where the user has at
 * least role need. Shown only when there is a choice: with one team, it is
 * that one. With allowAll, server admins may also pick every team
 * (EVERY_TEAM, the default for them).
 */
export function TeamPicker({
  value,
  onChange,
  need,
  help,
  allowAll = false,
}: {
  value: number | undefined
  onChange: (team: number) => void
  need: TeamRole
  help?: string
  allowAll?: boolean
}) {
  const { t } = useI18n()
  const teams = useTeamsWith(need)
  const isAdmin = useIsAdmin()
  const all = allowAll && isAdmin
  const first = all ? EVERY_TEAM : teams[0]?.id
  useEffect(() => {
    if (value === undefined && first !== undefined) onChange(first)
  }, [value, first, onChange])
  if (teams.length < 2 && !all) return null
  return (
    <Field label={t('teams.team')} help={help ?? t('teams.pickerHelp')}>
      <Select name="team" value={value ?? first} onChange={(event) => onChange(Number(event.target.value))}>
        {all ? <option value={EVERY_TEAM}>{t('teams.every')}</option> : null}
        {teams.map((team) => (
          <option key={team.id} value={team.id}>
            {team.name}
          </option>
        ))}
      </Select>
    </Field>
  )
}
