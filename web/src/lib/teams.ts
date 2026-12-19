import { useTeamsWith } from './session'

/** "Every team", for what a server admin may give to every team. */
export const EVERY_TEAM = 0

/** The name of a team the user sees ("" when unknown). */
export function useTeamName(): (id: number | null | undefined) => string {
  const teams = useTeamsWith('viewer')
  return (id) => teams.find((team) => team.id === id)?.name ?? ''
}
