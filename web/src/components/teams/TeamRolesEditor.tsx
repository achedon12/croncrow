import { useI18n } from '../../i18n/useI18n'
import type { Team, TeamRole, TeamRoleInput } from '../../lib/types'
import { Select } from '../ui/Form'

const ROLES: TeamRole[] = ['viewer', 'editor', 'admin']

/** A member's role in each team ("none": not a member), as a server admin sets them. */
export function TeamRolesEditor({ teams, value, onChange }: { teams: Team[]; value: TeamRoleInput[]; onChange: (value: TeamRoleInput[]) => void }) {
  const { t } = useI18n()
  const roleOf = (id: number) => value.find((m) => m.team_id === id)?.role ?? ''
  const set = (id: number, role: string) => {
    const rest = value.filter((m) => m.team_id !== id)
    onChange(role ? [...rest, { team_id: id, role: role as TeamRole }] : rest)
  }
  return (
    <fieldset className="space-y-2">
      <legend className="mb-1 text-13 font-medium text-fg">{t('teams.memberships')}</legend>
      <p className="text-xs text-fg-3">{t('teams.membershipsHelp')}</p>
      <ul className="divide-y divide-border rounded-lg border border-border">
        {teams.map((team) => (
          <li key={team.id} className="flex items-center gap-3 px-3 py-2">
            <span className="min-w-0 flex-1 truncate text-sm text-fg" translate="no">
              {team.name}
            </span>
            <Select aria-label={t('teams.roleIn', { name: team.name })} value={roleOf(team.id)} onChange={(event) => set(team.id, event.target.value)} wrapperClassName="w-36">
              <option value="">{t('teams.role.none')}</option>
              {ROLES.map((role) => (
                <option key={role} value={role}>
                  {t(`teams.role.${role}`)}
                </option>
              ))}
            </Select>
          </li>
        ))}
      </ul>
    </fieldset>
  )
}
