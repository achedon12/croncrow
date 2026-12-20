import type { DeployMarker } from '../../lib/types'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { safeDeployUrl } from '../../lib/deploys'

/**
 * Deployment markers over a chart that spans t0 to t1 (milliseconds): a dashed vertical line each,
 * with its title and time as a tooltip, opening its link (in a new tab) when it has one. Markers
 * outside the span are left out. Goes inside the chart's relatively positioned box; the job's
 * Deployments panel lists the same markers for keyboard and screen reader users.
 */
export function DeployMarks({ markers, t0, t1 }: { markers: DeployMarker[] | undefined; t0: number; t1: number }) {
  const { t } = useI18n()
  const f = useFormat()
  const span = Math.max(1, t1 - t0)
  const shown = (markers ?? []).filter((m) => {
    const at = Date.parse(m.at)
    return at >= t0 && at <= t1
  })
  return shown.map((m) => {
    const left = `${((Date.parse(m.at) - t0) / span) * 100}%`
    const label = t('deploys.mark', { title: m.title, time: f.shortDateTime(m.at) })
    const url = safeDeployUrl(m.url)
    const className =
      'group absolute inset-y-0 z-10 flex w-3 -translate-x-1/2 justify-center rounded-sm focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-accent'
    const line = (
      <>
        <span aria-hidden="true" className="h-full border-l border-dashed border-info/80 group-hover:border-info" />
        <span aria-hidden="true" className="absolute -top-1 size-2 rounded-full bg-info ring-2 ring-surface" />
      </>
    )
    return url ? (
      <a key={m.id} href={url} target="_blank" rel="noopener noreferrer" title={label} aria-label={label} data-testid="deploy-mark" className={className} style={{ left }}>
        {line}
      </a>
    ) : (
      <span key={m.id} role="img" title={label} aria-label={label} data-testid="deploy-mark" className={className} style={{ left }}>
        {line}
      </span>
    )
  })
}

/** The legend entry of the markers, when a chart shows some. */
export function DeployLegend() {
  const { t } = useI18n()
  return (
    <span className="flex items-center gap-1.5">
      <span className="h-3 border-l border-dashed border-info" aria-hidden="true" />
      {t('deploys.legend')}
    </span>
  )
}
