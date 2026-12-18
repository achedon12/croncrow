import { Compass } from 'lucide-react'
import { useI18n } from '../i18n/useI18n'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { ButtonLink } from '../components/ui/Button'

export function NotFoundPage() {
  const { t } = useI18n()
  useDocumentTitle(t('notFound.title'))
  return (
    <div className="grid min-h-[60dvh] place-items-center px-4 text-center">
      <div className="flex flex-col items-center">
        <span className="grid size-12 place-items-center rounded-xl bg-subtle text-muted">
          <Compass className="size-6" aria-hidden="true" />
        </span>
        <p className="mt-5 font-mono text-sm font-medium text-link">404</p>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight text-fg">{t('notFound.title')}</h1>
        <p className="mt-2 max-w-sm text-[0.9375rem] text-pretty text-muted">{t('notFound.body')}</p>
        <ButtonLink to="/" variant="primary" className="mt-6">
          {t('notFound.home')}
        </ButtonLink>
      </div>
    </div>
  )
}
