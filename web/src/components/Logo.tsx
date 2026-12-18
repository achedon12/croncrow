import { cn } from '../lib/cn'

/**
 * The crow mark (the geometry of public/logo.svg), drawn in the current text
 * colour with the eye and clock hands in the theme's accent.
 */
export function CrowMark({ className, title }: { className?: string; title?: string }) {
  return (
    <svg
      viewBox="0 0 64 64"
      className={cn('shrink-0', className)}
      role={title ? 'img' : undefined}
      aria-label={title}
      aria-hidden={title ? undefined : true}
      fill="none"
    >
      <g fill="currentColor">
        <path d="M15 45 1 57l3 4 18-9z" />
        <path d="M15.99 23.04 34.44 10.69A10 10 0 0 1 49.58 21.85L43.25 43.13A18 18 0 1 1 15.99 23.04z" />
        <path d="m47 12 17 8-17 6z" />
      </g>
      <circle cx="42" cy="17" r="2.5" fill="var(--mark)" />
      <path stroke="var(--mark)" strokeWidth="4" strokeLinecap="round" strokeLinejoin="round" d="M26 28v10l8 5" />
      <path stroke="currentColor" strokeWidth="3" strokeLinecap="round" d="M21 55v7m10-7v7" />
    </svg>
  )
}

/** Mark and name; the name uses the interface's own type. */
export function Wordmark({ className, compact }: { className?: string; compact?: boolean }) {
  return (
    <span className={cn('inline-flex items-center gap-2 text-fg', className)} translate="no">
      <CrowMark className="size-6" />
      {compact ? <span className="sr-only">Croncrow</span> : <span className="text-[1.0625rem] font-semibold tracking-[-0.02em]">croncrow</span>}
    </span>
  )
}
