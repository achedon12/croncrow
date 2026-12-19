import { TrendingDown, TrendingUp } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { durationAnomalyOf } from '../../lib/anomaly'
import { useFormat } from '../../lib/useFormat'
import type { Run } from '../../lib/types'
import { Badge } from '../ui/Badge'

type AnomalyRun = Pick<Run, 'duration_ms' | 'duration_anomaly' | 'expected_duration_ms'>

/** A run's anomaly in words ("3.2× its usual 2 min"), or null when it is not marked. */
function useAnomaly(run: AnomalyRun) {
  const { t } = useI18n()
  const f = useFormat()
  const a = durationAnomalyOf(run)
  if (!a) return null
  const usual = f.duration(a.usual)
  const detail =
    a.kind === 'long' ? t('anomaly.longDetail', { ratio: f.number(a.ratio), usual }) : t('anomaly.shortDetail', { percent: f.number(a.percent), usual })
  return { kind: a.kind, label: t(`anomaly.${a.kind}`), detail, Icon: a.kind === 'long' ? TrendingUp : TrendingDown }
}

/** Marks a run that took far longer or far shorter than its job's usual, with how much in its title. */
export function DurationAnomalyBadge({ run }: { run: AnomalyRun }) {
  const a = useAnomaly(run)
  if (!a) return null
  return (
    <span title={a.detail} className="inline-flex">
      <Badge tone="warning" icon={a.Icon}>
        {a.label}
        <span className="sr-only">: {a.detail}</span>
      </Badge>
    </span>
  )
}

/** The same mark as an icon, for tight places such as the jobs list. */
export function DurationAnomalyMark({ run }: { run: AnomalyRun }) {
  const a = useAnomaly(run)
  if (!a) return null
  return (
    <span title={a.detail} className="inline-flex text-warning">
      <a.Icon className="size-3.5" aria-hidden="true" strokeWidth={2.25} />
      <span className="sr-only">
        {a.label}: {a.detail}
      </span>
    </span>
  )
}
