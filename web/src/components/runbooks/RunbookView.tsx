import { Tag } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { Runbook } from '../../lib/types'
import { Markdown } from '../markdown/Markdown'
import { Badge } from '../ui/Badge'
import { RelativeTime } from '../ui/RelativeTime'

/** Who saved a runbook's latest version, and when. */
export function RunbookMeta({ runbook }: { runbook: Runbook }) {
  const { t } = useI18n()
  return (
    <p className="text-xs text-fg-3">
      {t('runbooks.savedBy', { version: runbook.version, email: runbook.updated_by || '—' })} · <RelativeTime value={runbook.updated_at} />
    </p>
  )
}

/** The runbooks of a job's tags, each under its tag. */
export function TagRunbooks({ list, headingLevel = 3 }: { list: Runbook[]; headingLevel?: 3 | 4 }) {
  const { t } = useI18n()
  const Heading = headingLevel === 3 ? 'h3' : 'h4'
  return (
    <>
      {list.map((rb) => (
        <section key={rb.tag} aria-label={t('runbooks.fromTag', { tag: rb.tag ?? '' })} className="rounded-lg border border-border bg-surface-2/40 px-4 py-3">
          <Heading className="mb-2 flex flex-wrap items-center gap-2 text-13 font-medium text-fg-2">
            {t('runbooks.fromTagLead')}
            <Badge tone="neutral" icon={Tag}>
              {rb.tag}
            </Badge>
          </Heading>
          <Markdown source={rb.body} headingOffset={headingLevel} />
          <div className="mt-2">
            <RunbookMeta runbook={rb} />
          </div>
        </section>
      ))}
    </>
  )
}
