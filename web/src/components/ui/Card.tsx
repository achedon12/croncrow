import type { HTMLAttributes, ReactNode } from 'react'
import { cn } from '../../lib/cn'

export function Card({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('rounded-xl border border-border bg-surface shadow-xs', className)} {...props} />
}

interface PanelProps {
  title: ReactNode
  description?: ReactNode
  icon?: ReactNode
  actions?: ReactNode
  children: ReactNode
  className?: string
  bodyClassName?: string
  id?: string
  /** Heading level, h2 by default. */
  level?: 2 | 3
}

/** A titled card; the heading labels the region. */
export function Panel({ title, description, icon, actions, children, className, bodyClassName, id, level = 2 }: PanelProps) {
  const headingId = id ? `${id}-title` : undefined
  const Heading = level === 2 ? 'h2' : 'h3'
  return (
    <section
      id={id}
      aria-labelledby={headingId}
      className={cn('flex min-w-0 flex-col rounded-xl border border-border bg-surface shadow-xs', className)}
    >
      <header className="flex min-h-12 flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 pt-3.5 pb-3 sm:px-5">
        <div className="flex min-w-0 items-center gap-2.5">
          {icon ? <span className="grid shrink-0 place-items-center text-fg-3">{icon}</span> : null}
          <div className="min-w-0">
            <Heading id={headingId} className="text-sm font-semibold text-fg">
              {title}
            </Heading>
            {description ? <p className="mt-0.5 text-13 text-fg-3">{description}</p> : null}
          </div>
        </div>
        {actions ? <div className="flex max-w-full flex-wrap items-center gap-2">{actions}</div> : null}
      </header>
      <div className={cn('min-w-0 flex-1 border-t border-border px-4 py-4 sm:px-5', bodyClassName)}>{children}</div>
    </section>
  )
}

/** Label and value pairs in a responsive grid. */
export function DetailList({ children, className }: { children: ReactNode; className?: string }) {
  return <dl className={cn('grid grid-cols-2 gap-x-6 gap-y-4', className)}>{children}</dl>
}

export function Detail({
  label,
  children,
  mono,
  className,
  wrap,
}: {
  label: ReactNode
  children: ReactNode
  mono?: boolean
  className?: string
  wrap?: boolean
}) {
  return (
    <div className={cn('min-w-0', className)}>
      <dt className="text-xs text-fg-3">{label}</dt>
      <dd
        className={cn(
          'mt-1 text-fg',
          mono ? 'font-mono text-[0.8125rem]' : 'text-sm',
          wrap ? 'wrap-break-word' : 'truncate',
        )}
        translate={mono ? 'no' : undefined}
      >
        {children}
      </dd>
    </div>
  )
}
