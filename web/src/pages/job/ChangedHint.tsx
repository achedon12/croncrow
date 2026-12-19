import { Link, useLocation } from 'react-router'
import { FilePenLine } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { useNow } from '../../lib/now'
import { useFormat } from '../../lib/useFormat'

/** How long the hint that a job's definition changed stays in its header. */
const RECENT_MS = 30 * 86_400_000

/** "Changed 3 days ago" in the job's header, for a recent change of its definition: opens the history of changes. */
export function ChangedHint({ at }: { at: string }) {
  const { t } = useI18n()
  const f = useFormat()
  const now = useNow()
  const location = useLocation()
  if (now.getTime() - Date.parse(at) > RECENT_MS) return null
  const params = new URLSearchParams(location.search)
  params.set('view', 'changes')
  params.delete('changes_page')
  return (
    <Link
      to={{ search: params.toString(), hash: 'history' }}
      title={f.dateTime(at)}
      className="inline-flex items-center gap-1.5 text-13 text-fg-3 hover:text-fg hover:underline"
    >
      <FilePenLine className="size-3.5" aria-hidden="true" />
      {t('changes.changedAgo', { when: f.relative(at, now) })}
    </Link>
  )
}
