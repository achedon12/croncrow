import type { ReactNode } from 'react'
import { CircleAlert, Info, TriangleAlert, type LucideIcon } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { errorMessage } from '../../lib/errors'
import { Button } from './Button'

/**
 * The icon of an empty state, set on a small schedule motif: a row of ticks
 * like the run strips, so empty screens still look like Croncrow.
 */
function EmptyArt({ icon: Icon, tone = 'neutral' }: { icon: LucideIcon; tone?: 'neutral' | 'success' }) {
  return (
    <div aria-hidden="true" className="relative grid h-16 w-28 place-items-center">
      <div className="absolute inset-x-0 top-1/2 flex -translate-y-1/2 items-center justify-between">
        {Array.from({ length: 9 }, (_, i) => (
          <span
            key={i}
            className={cn('w-1 rounded-full', tone === 'success' ? 'bg-success/25' : 'bg-border-strong/70')}
            style={{ height: `${[10, 16, 12, 20, 0, 18, 12, 16, 10][i]}px`, opacity: i === 4 ? 0 : 1 - Math.abs(4 - i) * 0.16 }}
          />
        ))}
      </div>
      <span
        className={cn(
          'relative grid size-11 place-items-center rounded-xl border bg-surface shadow-sm',
          tone === 'success' ? 'border-success/30 text-success' : 'border-border text-fg-2',
        )}
      >
        <Icon className="size-5" aria-hidden="true" />
      </span>
    </div>
  )
}

interface EmptyStateProps {
  icon: LucideIcon
  title: string
  body?: ReactNode
  action?: ReactNode
  className?: string
  compact?: boolean
  tone?: 'neutral' | 'success'
}

export function EmptyState({ icon, title, body, action, className, compact, tone }: EmptyStateProps) {
  if (compact) {
    const Icon = icon
    return (
      <div className={cn('flex items-center gap-3 px-1 py-2 text-left', className)}>
        <span
          className={cn(
            'grid size-8 shrink-0 place-items-center rounded-lg',
            tone === 'success' ? 'bg-success-soft text-success' : 'bg-surface-2 text-fg-3',
          )}
        >
          <Icon className="size-4" aria-hidden="true" />
        </span>
        <div className="min-w-0">
          <p className="text-sm text-fg-2">{title}</p>
          {body ? <p className="mt-0.5 text-13 text-fg-3">{body}</p> : null}
        </div>
      </div>
    )
  }
  return (
    <div className={cn('flex flex-col items-center px-6 py-12 text-center sm:py-16', className)}>
      <EmptyArt icon={icon} tone={tone} />
      <p className="mt-5 text-[0.9375rem] font-semibold text-fg">{title}</p>
      {body ? <p className="mt-1.5 max-w-md text-sm text-fg-3">{body}</p> : null}
      {action ? <div className="mt-6 flex flex-wrap justify-center gap-2">{action}</div> : null}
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
      <p className="mt-1.5 max-w-md text-sm text-fg-3">{errorMessage(error, t)}</p>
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
      <span className="min-w-0 wrap-break-word">{children}</span>
    </p>
  )
}

const CALLOUT = {
  info: { icon: Info, box: 'border-border bg-surface-2', iconClass: 'text-fg-3' },
  warning: { icon: TriangleAlert, box: 'border-warning/30 bg-warning-soft', iconClass: 'text-warning' },
  danger: { icon: CircleAlert, box: 'border-danger/30 bg-danger-soft', iconClass: 'text-danger' },
}

/** A short note in the flow of a page; the text stays in the body colour for contrast. */
export function Callout({
  tone = 'info',
  children,
  className,
  icon,
  role,
}: {
  tone?: keyof typeof CALLOUT
  children: ReactNode
  className?: string
  icon?: LucideIcon
  role?: 'alert' | 'status'
}) {
  const style = CALLOUT[tone]
  const Icon = icon ?? style.icon
  return (
    <div role={role} className={cn('flex items-start gap-2.5 rounded-lg border px-3.5 py-3 text-sm text-fg', style.box, className)}>
      <Icon className={cn('mt-0.5 size-4 shrink-0', style.iconClass)} aria-hidden="true" />
      <div className="min-w-0 flex-1 wrap-break-word">{children}</div>
    </div>
  )
}
