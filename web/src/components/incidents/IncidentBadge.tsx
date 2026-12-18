import { useI18n } from '../../i18n/useI18n'
import type { IncidentStatus } from '../../lib/types'
import { Badge } from '../ui/Badge'
import { INCIDENT_STATUS } from '../ui/status'

export function IncidentStatusBadge({ status, className }: { status: IncidentStatus; className?: string }) {
  const { t } = useI18n()
  const { tone, icon } = INCIDENT_STATUS[status]
  return (
    <Badge tone={tone} icon={icon} className={className}>
      {t(`incident.status.${status}`)}
    </Badge>
  )
}
