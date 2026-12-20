import { CircleCheck, PencilLine } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { PostmortemStatus } from '../../lib/types'
import { Badge } from '../../components/ui/Badge'

/** A post-mortem's status: a draft, or published. */
export function PostmortemStatusBadge({ status }: { status: PostmortemStatus }) {
  const { t } = useI18n()
  return status === 'published' ? (
    <Badge tone="success" icon={CircleCheck}>
      {t('postmortem.status.published')}
    </Badge>
  ) : (
    <Badge tone="neutral" icon={PencilLine}>
      {t('postmortem.status.draft')}
    </Badge>
  )
}
