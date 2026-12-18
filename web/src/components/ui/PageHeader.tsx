import type { ReactNode } from 'react'
import { ChevronLeft } from 'lucide-react'
import { Link } from 'react-router'

interface PageHeaderProps {
  title: ReactNode
  lead?: ReactNode
  actions?: ReactNode
  back?: { to: string; label: string }
  meta?: ReactNode
  /** Shown before the title, e.g. a status icon. */
  leading?: ReactNode
}

export function PageHeader({ title, lead, actions, back, meta, leading }: PageHeaderProps) {
  return (
    <header className="mb-6 lg:mb-7">
      {back ? (
        <Link
          to={back.to}
          className="-ml-1.5 mb-2 inline-flex h-7 items-center gap-0.5 rounded-md pl-0.5 pr-2 text-13 font-medium text-fg-3 transition-colors duration-150 hover:bg-surface-2 hover:text-fg pointer-coarse:h-10"
        >
          <ChevronLeft className="size-4" aria-hidden="true" />
          {back.label}
        </Link>
      ) : null}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex min-w-0 items-start gap-3">
          {leading}
          <div className="min-w-0">
            <h1 className="text-[1.375rem] leading-tight font-semibold tracking-[-0.015em] text-fg wrap-break-word sm:text-2xl">{title}</h1>
            {meta ? <div className="mt-2.5 flex flex-wrap items-center gap-x-2 gap-y-1.5">{meta}</div> : null}
            {lead ? <p className="mt-1.5 max-w-2xl text-sm text-fg-3">{lead}</p> : null}
          </div>
        </div>
        {actions ? <div className="flex shrink-0 flex-wrap items-center gap-2">{actions}</div> : null}
      </div>
    </header>
  )
}
