import { useNow } from '../../lib/now'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'

/** "5 min ago", with the exact local time on hover and for assistive tech. */
export function RelativeTime({ value, className, timeZone }: { value: string; className?: string; timeZone?: string }) {
  const now = useNow()
  const f = useFormat()
  return (
    <time dateTime={value} title={f.dateTime(value, timeZone)} className={cn('tabular', className)}>
      {f.relative(value, now)}
    </time>
  )
}

/** "in 2 h 05 min" style countdown to a future run, refreshed with the shared clock. */
export function Countdown({ value, className }: { value: string; className?: string }) {
  const now = useNow()
  const f = useFormat()
  const left = f.countdown(value, now)
  return (
    <time dateTime={value} title={f.dateTime(value)} className={cn('tabular', className)}>
      {left ?? f.relative(value, now)}
    </time>
  )
}
