import { cn } from '../lib/cn'

/** The wordmark, in its light- or dark-background variant. */
export function Wordmark({ className }: { className?: string }) {
  return (
    <span className={cn('inline-flex', className)}>
      <img src="/wordmark.svg" alt="Croncrow" width={116} height={28} className="h-7 w-auto dark:hidden" />
      <img src="/wordmark-dark.svg" alt="Croncrow" width={116} height={28} className="hidden h-7 w-auto dark:block" />
    </span>
  )
}

export function Mark({ size = 40, className }: { size?: number; className?: string }) {
  return (
    <span className={cn('inline-flex', className)}>
      <img src="/logo.svg" alt="" width={size} height={size} className="dark:hidden" />
      <img src="/logo-dark.svg" alt="" width={size} height={size} className="hidden dark:block" />
    </span>
  )
}
