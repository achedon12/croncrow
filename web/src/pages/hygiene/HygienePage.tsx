import { useMemo } from 'react'
import { useSearchParams } from 'react-router'
import { Stethoscope } from 'lucide-react'
import { useHygiene } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { HYGIENE_CHECKS, HYGIENE_SEVERITIES, isHygieneCheck, isHygieneSeverity } from '../../lib/hygiene'
import { useI18n } from '../../i18n/useI18n'
import type { HygieneCheck, HygieneFinding, HygieneSeverity } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Select, Switch } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { HygieneFindingView } from '../../components/hygiene/HygieneFindingView'

/** The findings of one check, by host. */
function CheckGroup({ check, items }: { check: HygieneCheck; items: HygieneFinding[] }) {
  const { t, tn } = useI18n()
  const hosts = new Map<number, { hostname: string; items: HygieneFinding[] }>()
  for (const item of items) {
    const entry = hosts.get(item.host_id) ?? { hostname: item.hostname, items: [] }
    entry.items.push(item)
    hosts.set(item.host_id, entry)
  }
  const headingId = `hygiene-${check}`
  return (
    <section aria-labelledby={headingId}>
      <Card className="overflow-hidden">
        <header className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1 border-b border-border px-4 py-3 sm:px-5">
          <h2 id={headingId} className="text-sm font-semibold text-fg">
            {t(`hygiene.check.${check}`)}
          </h2>
          <span className="text-13 text-fg-3">{tn('hygiene.findings', items.length)}</span>
        </header>
        {[...hosts.entries()].map(([hostId, host]) => (
          <div key={hostId} className="border-b border-border last:border-b-0">
            <h3 className="bg-surface-2 px-4 py-1.5 text-xs font-medium text-fg-2 sm:px-5" translate="no">
              {host.hostname} · {host.items.length}
            </h3>
            <div className="divide-y divide-border">
              {host.items.map((item) => (
                <HygieneFindingView key={`${item.job_id}-${item.check}`} finding={item} />
              ))}
            </div>
          </div>
        ))}
      </Card>
    </section>
  )
}

/** Crontab hygiene: the usual mistakes of the crontab lines the user sees, grouped by check and by host. */
export function HygienePage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('hygiene.title'))
  const [params, setParams] = useSearchParams()
  const hostParam = Number(params.get('host') ?? '')
  const host = Number.isInteger(hostParam) && hostParam > 0 ? hostParam : undefined
  const check = isHygieneCheck(params.get('check')) ? (params.get('check') as HygieneCheck) : undefined
  const severity = isHygieneSeverity(params.get('severity')) ? (params.get('severity') as HygieneSeverity) : undefined
  const showIgnored = params.get('ignored') === '1'
  const filters = useMemo(
    () => ({ ...(host ? { host } : {}), ...(check ? { check } : {}), ...(severity ? { severity } : {}), ...(showIgnored ? { include_ignored: 1 as const } : {}) }),
    [host, check, severity, showIgnored],
  )
  const hygiene = useHygiene(filters)
  const set = (key: string, value: string) => {
    const next = new URLSearchParams(params)
    if (value) next.set(key, value)
    else next.delete(key)
    setParams(next, { replace: true })
  }
  const data = hygiene.data
  const open = data ? Object.values(data.by_check).reduce((a, b) => a + (b ?? 0), 0) : 0
  const groups = HYGIENE_CHECKS.map((c) => ({ check: c, items: (data?.items ?? []).filter((item) => item.check === c) })).filter((g) => g.items.length)
  const filtered = !!(host || check || severity)
  return (
    <>
      <PageHeader
        title={t('hygiene.title')}
        lead={data && open ? `${tn('hygiene.count', open)} · ${tn('hygiene.jobsChecked', data.jobs)}` : t('hygiene.lead')}
        back={{ to: '/jobs', label: t('nav.jobs') }}
      />
      <div className="mb-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
        <label className="space-y-1 text-13 text-fg-2">
          <span>{t('hygiene.filterHost')}</span>
          <Select value={host ?? ''} onChange={(event) => set('host', event.target.value)}>
            <option value="">{t('hygiene.allHosts')}</option>
            {(data?.by_host ?? []).map((h) => (
              <option key={h.host_id} value={h.host_id}>
                {h.hostname} ({h.count})
              </option>
            ))}
            {host && data && !data.by_host.some((h) => h.host_id === host) ? <option value={host}>#{host}</option> : null}
          </Select>
        </label>
        <label className="space-y-1 text-13 text-fg-2">
          <span>{t('hygiene.filterCheck')}</span>
          <Select value={check ?? ''} onChange={(event) => set('check', event.target.value)}>
            <option value="">{t('hygiene.allChecks')}</option>
            {HYGIENE_CHECKS.map((c) => (
              <option key={c} value={c}>
                {t(`hygiene.check.${c}`)} ({data?.by_check[c] ?? 0})
              </option>
            ))}
          </Select>
        </label>
        <label className="space-y-1 text-13 text-fg-2">
          <span>{t('hygiene.filterSeverity')}</span>
          <Select value={severity ?? ''} onChange={(event) => set('severity', event.target.value)}>
            <option value="">{t('hygiene.allSeverities')}</option>
            {HYGIENE_SEVERITIES.map((s) => (
              <option key={s} value={s}>
                {t(`hygiene.severity.${s}`)} ({data?.by_severity[s] ?? 0})
              </option>
            ))}
          </Select>
        </label>
      </div>
      <div className="mb-4">
        <Switch
          checked={showIgnored}
          onChange={(value) => set('ignored', value ? '1' : '')}
          label={t('hygiene.showIgnored')}
          description={data ? tn('hygiene.ignoredCount', data.ignored) : undefined}
        />
      </div>
      {data?.skipped.path ? (
        <Callout className="mb-4">{tn('hygiene.pathUnknown', data.skipped.path)}</Callout>
      ) : null}
      {data?.truncated ? (
        <Callout tone="warning" className="mb-4">
          {t('hygiene.truncated')}
        </Callout>
      ) : null}
      {hygiene.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        </Card>
      ) : hygiene.isError ? (
        <Card>
          <ErrorState error={hygiene.error} onRetry={() => hygiene.refetch()} />
        </Card>
      ) : groups.length === 0 ? (
        <Card>
          <EmptyState icon={Stethoscope} title={t('hygiene.emptyTitle')} body={t(filtered ? 'hygiene.emptyFiltered' : 'hygiene.emptyBody')} />
        </Card>
      ) : (
        <div className="space-y-4">
          {groups.map((g) => (
            <CheckGroup key={g.check} check={g.check} items={g.items} />
          ))}
        </div>
      )}
    </>
  )
}
