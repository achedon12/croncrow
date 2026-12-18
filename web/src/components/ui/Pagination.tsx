import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import { pageCount } from '../../lib/filters'
import { useFormat } from '../../lib/useFormat'
import { IconButton } from './Button'

interface PaginationProps {
  page: number
  perPage: number
  total: number
  onPage: (page: number) => void
}

export function Pagination({ page, perPage, total, onPage }: PaginationProps) {
  const { t } = useI18n()
  const f = useFormat()
  const pages = pageCount(total, perPage)
  if (total === 0) return null
  const from = (page - 1) * perPage + 1
  const to = Math.min(total, page * perPage)
  return (
    <nav aria-label={t('common.pagination')} className="flex items-center justify-between gap-3 border-t border-border px-4 py-2.5 text-13 sm:px-5">
      <p className="tabular whitespace-nowrap text-fg-3">
        {t('common.showing', { from: f.number(from), to: f.number(to), total: f.number(total) })}
      </p>
      {pages > 1 ? (
        <div className="flex items-center gap-1">
          <span className="tabular mr-1 hidden text-fg-3 sm:inline">{t('common.pageOf', { page: f.number(page), pages: f.number(pages) })}</span>
          <IconButton label={t('common.previous')} size="sm" onClick={() => onPage(page - 1)} disabled={page <= 1} className="border border-border">
            <ChevronLeft className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton label={t('common.next')} size="sm" onClick={() => onPage(page + 1)} disabled={page >= pages} className="border border-border">
            <ChevronRight className="size-4" aria-hidden="true" />
          </IconButton>
        </div>
      ) : null}
    </nav>
  )
}
