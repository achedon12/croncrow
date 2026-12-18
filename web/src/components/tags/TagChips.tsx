import { Link } from 'react-router'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'

const chip = 'inline-flex h-5 max-w-40 shrink-0 items-center rounded-md px-1.5 font-mono text-[0.6875rem] font-medium'

/** One tag: plain for a job's own, dashed for one it inherits from its host. */
export function TagChip({ tag, inherited, to, className }: { tag: string; inherited?: boolean; to?: string; className?: string }) {
  const { t } = useI18n()
  const classes = cn(
    chip,
    inherited ? 'border border-dashed border-border-strong text-fg-3' : 'bg-surface-2 text-fg-2',
    to && 'relative z-10 hover:text-fg hover:underline',
    className,
  )
  const label = <span className="truncate">{tag}</span>
  const title = inherited ? t('tags.fromHost', { tag }) : tag
  return to ? (
    <Link to={to} className={classes} title={title} translate="no">
      {label}
    </Link>
  ) : (
    <span className={classes} title={title} translate="no">
      {label}
      {inherited ? <span className="sr-only"> {t('tags.inherited')}</span> : null}
    </span>
  )
}

/**
 * A job's tags: its own, then those of its host (dashed). Each links to the
 * jobs list filtered on it when `link` is set.
 */
export function TagChips({ tags, inherited = [], link, className }: { tags?: string[]; inherited?: string[]; link?: boolean; className?: string }) {
  const { t } = useI18n()
  const own = tags ?? []
  const fromHost = inherited.filter((tag) => !own.includes(tag))
  if (!own.length && !fromHost.length) return null
  const to = (tag: string) => (link ? `/jobs?tag=${encodeURIComponent(tag)}` : undefined)
  return (
    <ul aria-label={t('tags.title')} className={cn('flex min-w-0 flex-wrap items-center gap-1', className)}>
      {own.map((tag) => (
        <li key={tag} className="flex min-w-0">
          <TagChip tag={tag} to={to(tag)} />
        </li>
      ))}
      {fromHost.map((tag) => (
        <li key={`host-${tag}`} className="flex min-w-0">
          <TagChip tag={tag} inherited to={to(tag)} />
        </li>
      ))}
    </ul>
  )
}
