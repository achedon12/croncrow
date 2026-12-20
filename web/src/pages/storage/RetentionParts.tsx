import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { RETENTION_OUTPUT_CHOICES } from '../../lib/limits'
import type { RetentionPreview } from '../../lib/types'
import { Select } from '../../components/ui/Form'

/** What a rule keeps: its days (or the days of the rules below) and its output limit. */
export function RuleSummary({ days, maxOutput }: { days: number; maxOutput?: number }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  return (
    <span className="flex shrink-0 flex-col items-end text-right">
      <span className="tabular text-13 text-fg-2">{days ? tn('storage.keepDays', days) : t('retention10.daysBelow')}</span>
      {maxOutput ? <span className="tabular text-xs text-fg-3">{t('retention10.outputCut', { size: f.bytes(maxOutput) })}</span> : null}
    </span>
  )
}

/** The output limit of a rule, from a fixed list (and the rule's own value when it is not in it). */
export function OutputSelect({ defaultValue = 0, ...props }: { defaultValue?: number; name: string; id?: string; disabled?: boolean }) {
  const { t } = useI18n()
  const f = useFormat()
  const choices = [...new Set([...RETENTION_OUTPUT_CHOICES, ...(defaultValue ? [defaultValue] : [])])].sort((a, b) => a - b)
  return (
    <Select {...props} defaultValue={String(defaultValue)}>
      <option value="0">{t('retention10.outputNone')}</option>
      {choices.map((size) => (
        <option key={size} value={size}>
          {f.bytes(size)}
        </option>
      ))}
    </Select>
  )
}

/** What the next cleanup would remove, as a preview gives it; per team when asked. */
export function PreviewBox({ preview, teams }: { preview: RetentionPreview; teams?: boolean }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const busy = preview.teams.filter((team) => team.freed_bytes > 0 || team.runs > 0)
  return (
    <div role="status" aria-label={t('retention10.previewTitle')} className="space-y-2 rounded-lg border border-border bg-surface-2 px-3 py-2.5 text-13">
      <p className="font-medium text-fg">{t('retention10.previewTitle')}</p>
      {preview.runs === 0 && preview.trimmed_runs === 0 ? (
        <p className="text-fg-2">{t('retention10.previewNothing')}</p>
      ) : (
        <ul className="space-y-0.5 text-fg-2">
          <li>{tn('retention10.previewDeletes', preview.runs, { size: f.bytes(preview.output_bytes) })}</li>
          <li>{tn('retention10.previewTrims', preview.trimmed_runs, { size: f.bytes(preview.trimmed_bytes) })}</li>
          <li className="font-medium text-fg">{t('retention10.previewFreed', { size: f.bytes(preview.freed_bytes) })}</li>
        </ul>
      )}
      {teams && busy.length > 0 ? (
        <table className="w-full text-xs">
          <caption className="sr-only">{t('retention10.byTeam')}</caption>
          <thead>
            <tr className="text-left text-fg-3">
              <th scope="col" className="py-1 font-medium">
                {t('teams.team')}
              </th>
              <th scope="col" className="py-1 text-right font-medium">
                {t('storage.runs')}
              </th>
              <th scope="col" className="py-1 text-right font-medium">
                {t('retention10.freed')}
              </th>
            </tr>
          </thead>
          <tbody>
            {busy.map((team) => (
              <tr key={team.team_id} className="border-t border-border">
                <td className="py-1 pr-2 text-fg" translate="no">
                  {team.team_name}
                </td>
                <td className="tabular py-1 text-right">{f.number(team.runs)}</td>
                <td className="tabular py-1 text-right">{f.bytes(team.freed_bytes)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : null}
    </div>
  )
}
