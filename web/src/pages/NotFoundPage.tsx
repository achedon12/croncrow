import { Compass, Search } from 'lucide-react'
import { useI18n } from '../i18n/useI18n'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { ButtonLink } from '../components/ui/Button'

export function NotFoundPage() {
  const { t } = useI18n()
  useDocumentTitle(t('notFound.title'))
  return (
    <div className="grid min-h-[60dvh] place-items-center px-4 text-center">
      <div className="flex flex-col items-center">
        <span className="grid size-12 place-items-center rounded-xl border border-border bg-surface text-fg-3 shadow-xs">
          <Compass className="size-6" aria-hidden="true" />
        </span>
        <p className="mt-5 font-mono text-sm font-medium text-accent-text">404</p>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight text-fg">{t('notFound.title')}</h1>
        <p className="mt-2 max-w-sm text-[0.9375rem] text-pretty text-fg-3">{t('notFound.body')}</p>
        <div className="mt-6 flex flex-wrap justify-center gap-2">
          <ButtonLink to="/" variant="primary">
            {t('notFound.home')}
          </ButtonLink>
          <ButtonLink to="/jobs" icon={<Search className="size-4" aria-hidden="true" />}>
            {t('notFound.jobs')}
          </ButtonLink>
        </div>
      </div>
    </div>
  )
}
