import { useNow } from '../../lib/now'
import { useFormat } from '../../lib/useFormat'
import { cn } from '../../lib/cn'

/** "5 min ago", with the exact local time on hover and for assistive tech. */
export function RelativeTime({ value, className, timeZone }: { value: string; className?: string; timeZone?: string }) {
  const now = useNow()
  const f = useFormat()
  const exact = f.dateTime(value, timeZone)
  return (
    <time dateTime={value} title={exact} className={cn('tabular-nums', className)}>
      {f.relative(value, now)}
    </time>
  )
}
