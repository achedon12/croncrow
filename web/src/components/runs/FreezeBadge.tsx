import { Snowflake } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { Run } from '../../lib/types'
import { Badge } from '../ui/Badge'

/** Marks a run that started during a freeze period of a holiday calendar covering its job. */
export function FreezeBadge({ run }: { run: Pick<Run, 'in_freeze'> }) {
  const { t } = useI18n()
  if (!run.in_freeze) return null
  return (
    <span title={t('holidays.inFreezeHelp')} className="inline-flex">
      <Badge tone="info" icon={Snowflake}>
        {t('holidays.inFreeze')}
      </Badge>
    </span>
  )
}
