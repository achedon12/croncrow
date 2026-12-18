import { Terminal } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { Badge } from '../../components/ui/Badge'

/** Marks a host polled over SSH, without an agent. */
export function SshBadge({ className }: { className?: string }) {
  const { t } = useI18n()
  return (
    <Badge tone="info" icon={Terminal} className={className}>
      {t('ssh.badge')}
    </Badge>
  )
}
