import type { ReactNode } from 'react'
import { CircleAlert, type LucideIcon } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { errorMessage } from '../../lib/errors'
import { Button } from './Button'

interface EmptyStateProps {
  icon: LucideIcon
  title: string
  body?: ReactNode
  action?: ReactNode
  className?: string
  compact?: boolean
}

export function EmptyState({ icon: Icon, title, body, action, className, compact }: EmptyStateProps) {
  return (
    <div className={cn('flex flex-col items-center text-center', compact ? 'px-4 py-8' : 'px-6 py-14', className)}>
      <span className="grid size-11 place-items-center rounded-xl bg-subtle text-muted">
        <Icon className="size-5" aria-hidden="true" />
      </span>
      <p className="mt-4 text-[0.9375rem] font-semibold text-fg">{title}</p>
      {body ? <p className="mt-1.5 max-w-md text-sm text-pretty text-muted">{body}</p> : null}
      {action ? <div className="mt-5">{action}</div> : null}
    </div>
  )
}

export function ErrorState({ error, onRetry, className }: { error: unknown; onRetry?: () => void; className?: string }) {
  const { t } = useI18n()
  return (
    <div role="alert" className={cn('flex flex-col items-center px-6 py-12 text-center', className)}>
      <span className="grid size-11 place-items-center rounded-xl bg-danger-soft text-danger">
        <CircleAlert className="size-5" aria-hidden="true" />
      </span>
      <p className="mt-4 text-[0.9375rem] font-semibold text-fg">{t('common.error.title')}</p>
      <p className="mt-1.5 max-w-md text-sm text-pretty text-muted">{errorMessage(error, t)}</p>
      {onRetry ? (
        <Button className="mt-5" onClick={onRetry}>
          {t('common.retry')}
        </Button>
      ) : null}
    </div>
  )
}

export function InlineError({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="flex items-start gap-2 rounded-lg bg-danger-soft px-3 py-2.5 text-sm text-danger">
      <CircleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>{children}</span>
    </p>
  )
}
