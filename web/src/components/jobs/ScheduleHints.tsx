import { Lightbulb } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import { scheduleWarningText } from '../../lib/scheduleWarnings'
import type { ScheduleWarning } from '../../lib/types'

/** Calm hints about possible mistakes in a cron schedule, one sentence each. */
export function ScheduleHints({ warnings, className }: { warnings: ScheduleWarning[] | undefined; className?: string }) {
  const { t, locale } = useI18n()
  const items = (warnings ?? []).map((w) => scheduleWarningText(w, t, locale)).filter((text): text is string => Boolean(text))
  if (!items.length) return null
  return (
    <section aria-label={t('lint.title')} className={cn('rounded-lg border border-border bg-surface-2/50 px-3 py-2.5', className)}>
      <ul className="space-y-2">
        {items.map((text) => (
          <li key={text} className="flex gap-2 text-13 text-pretty text-fg-2">
            <Lightbulb className="mt-0.5 size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
            <span>{text}</span>
          </li>
        ))}
      </ul>
    </section>
  )
}
