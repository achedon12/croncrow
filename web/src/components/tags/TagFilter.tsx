import { Tag } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { useTags } from '../../lib/queries'
import { cn } from '../../lib/cn'

const chip = (active: boolean) =>
  cn(
    'inline-flex h-7 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium transition-colors duration-150 pointer-coarse:h-10',
    active ? 'border-fg bg-fg text-canvas' : 'border-border bg-surface text-fg-2 hover:border-border-strong hover:text-fg',
  )

/** Filter chips, one per tag in use; nothing when no tag exists. */
export function TagFilter({ value, onChange, className }: { value: string | undefined; onChange: (tag: string | undefined) => void; className?: string }) {
  const { t } = useI18n()
  const f = useFormat()
  const tags = useTags()
  const list = tags.data ?? []
  const known = value && !list.some((c) => c.tag === value) ? [{ tag: value, jobs: 0, hosts: 0 }, ...list] : list
  if (!known.length) return null
  return (
    <div role="group" aria-label={t('tags.filter')} className={cn('flex flex-wrap items-center gap-1.5', className)}>
      <Tag className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
      <button type="button" aria-pressed={!value} onClick={() => onChange(undefined)} className={chip(!value)}>
        {t('tags.all')}
      </button>
      {known.map(({ tag, jobs }) => {
        const active = value === tag
        return (
          <button key={tag} type="button" aria-pressed={active} onClick={() => onChange(active ? undefined : tag)} className={chip(active)}>
            <span className="font-mono" translate="no">
              {tag}
            </span>
            {tags.data ? <span className="tabular opacity-70">{f.number(jobs)}</span> : null}
          </button>
        )
      })}
    </div>
  )
}
