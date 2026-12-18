import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { pageCount } from '../../lib/filters'
import { useFormat } from '../../lib/useFormat'
import { Button } from './Button'

interface PaginationProps {
  page: number
  perPage: number
  total: number
  onPage: (page: number) => void
  /** Arrows only, for narrow panels. */
  compact?: boolean
}

export function Pagination({ page, perPage, total, onPage, compact }: PaginationProps) {
  const { t } = useI18n()
  const f = useFormat()
  const pages = pageCount(total, perPage)
  if (total === 0) return null
  const from = (page - 1) * perPage + 1
  const to = Math.min(total, page * perPage)
  return (
    <nav
      aria-label={t('common.pagination')}
      className="flex items-center justify-between gap-3 border-t border-line px-4 py-3 text-sm sm:px-5"
    >
      <p className="whitespace-nowrap text-muted tabular-nums">
        {t('common.showing', { from: f.number(from), to: f.number(to), total: f.number(total) })}
      </p>
      {pages > 1 ? (
        <div className="flex items-center gap-2">
          <span className="sr-only">{t('common.pageOf', { page, pages })}</span>
          <Button
            size="sm"
            onClick={() => onPage(page - 1)}
            disabled={page <= 1}
            icon={<ChevronLeft className="size-4" aria-hidden="true" />}
            aria-label={t('common.previous')}
          >
            {compact ? null : <span className="hidden sm:inline">{t('common.previous')}</span>}
          </Button>
          <Button size="sm" onClick={() => onPage(page + 1)} disabled={page >= pages} aria-label={t('common.next')}>
            {compact ? null : <span className="hidden sm:inline">{t('common.next')}</span>}
            <ChevronRight className="size-4" aria-hidden="true" />
          </Button>
        </div>
      ) : null}
    </nav>
  )
}
