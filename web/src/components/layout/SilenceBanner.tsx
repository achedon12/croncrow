import { Link, useLocation } from 'react-router'
import { BellOff } from 'lucide-react'
import { useSilences } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'

/** While a silence is active, every page says so: alerts are recorded but not sent. */
export function SilenceBanner() {
  const { t, tn } = useI18n()
  const f = useFormat()
  const location = useLocation()
  const silences = useSilences()
  const active = (silences.data ?? []).filter((s) => s.active)
  if (!active.length) return null
  const everything = active.find((s) => s.scope === 'all')
  const text = everything
    ? everything.window_end
      ? t('silences.bannerAll', { time: f.shortDateTime(everything.window_end) })
      : t('silences.bannerAllNoEnd')
    : tn('silences.banner', active.length)
  return (
    <div role="status" className="mb-5 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-accent/30 bg-accent-soft px-3.5 py-2.5 text-sm text-fg">
      <BellOff className="size-4 shrink-0 text-accent-text" aria-hidden="true" />
      <span className="min-w-0 flex-1">{text}</span>
      {location.pathname !== '/silences' ? (
        <Link to="/silences" className="font-medium text-accent-text hover:underline">
          {t('silences.manage')}
        </Link>
      ) : null}
    </div>
  )
}
