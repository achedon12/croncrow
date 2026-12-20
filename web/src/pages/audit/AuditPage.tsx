import { useId, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { FileDown, ScrollText, ShieldAlert } from 'lucide-react'
import { AUDIT_PER_PAGE, useAudit } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useIsAdmin } from '../../lib/session'
import { DAY_PATTERN as DATE, dayBound } from '../../lib/dates'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { api } from '../../lib/api'
import type { AuditEntry, AuditExportFormat, AuditFilters } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Button, ButtonAnchor } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Segmented, Select } from '../../components/ui/Form'
import { SearchField } from '../../components/ui/SearchField'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { Pagination } from '../../components/ui/Pagination'

/** Action families offered in the filter; the server filters by prefix when the value ends with a dot. */
const ACTIONS = [
  'incident.',
  'job.',
  'channel.',
  'escalation.',
  'silence.',
  'check.',
  'host.',
  'user.',
  'api_token.',
  'enrollment_token.',
  'settings.',
  'status_page.',
  'retention_rule.',
  'storage.',
  'backup.',
  'config.',
  'ssh_host.',
  'runbook.',
  'audit.',
  'audit_webhook.',
] as const

/** Where an entry's target can be seen: the runbooks link to their page, with their history. */
function targetLink(entry: AuditEntry): string | null {
  if (!entry.action.startsWith('runbook.')) return null
  if (entry.target_type === 'job' && entry.target_id) return `/jobs/${entry.target_id}#runbook`
  if (entry.target_type === 'tag') return '/teams#tag-runbooks'
  return null
}

function parseParams(params: URLSearchParams) {
  const page = Number(params.get('page'))
  return {
    q: params.get('q')?.trim() ?? '',
    action: params.get('action') ?? '',
    from: DATE.test(params.get('from') ?? '') ? params.get('from')! : '',
    to: DATE.test(params.get('to') ?? '') ? params.get('to')! : '',
    page: Number.isInteger(page) && page > 0 ? page : 1,
  }
}

/** Who did it: an account, or an acknowledgement link sent to a channel. */
function ActorText({ actor, token }: { actor: string; token?: string }) {
  const { t } = useI18n()
  if (actor.startsWith('link:')) return <span className="text-fg-2">{t('incident.viaLink', { channel: actor.slice(5) })}</span>
  if (token) {
    // The token's owner, then the token the change was made with.
    return (
      <>
        <span translate="no">{actor || t('audit.system')}</span>
        <span className="block text-xs text-fg-3">{t('audit.viaToken', { name: token })}</span>
      </>
    )
  }
  return <span translate="no">{actor || t('audit.system')}</span>
}

function EntryRow({ entry }: { entry: AuditEntry }) {
  const f = useFormat()
  const link = targetLink(entry)
  return (
    <tr className="align-top">
      <td className="tabular px-4 py-2.5 whitespace-nowrap text-fg-2 sm:pl-5">
        <time dateTime={entry.at} title={f.dateTime(entry.at)}>
          {f.shortDateTime(entry.at)}
        </time>
      </td>
      <td className="max-w-56 truncate px-4 py-2.5 text-fg">
        <ActorText actor={entry.actor} token={entry.api_token} />
      </td>
      <td className="px-4 py-2.5 whitespace-nowrap">
        <code className="rounded-md border border-border bg-surface-2 px-1.5 py-0.5 font-mono text-xs text-fg">{entry.action}</code>
      </td>
      <td className="max-w-64 px-4 py-2.5 wrap-break-word text-fg" translate="no">
        {entry.target && link ? (
          <Link to={link} className="font-medium text-accent-text hover:underline">
            {entry.target}
          </Link>
        ) : (
          entry.target || <span className="text-fg-3">—</span>
        )}
      </td>
      <td className="max-w-80 px-4 py-2.5 wrap-break-word text-fg-2">{entry.details || <span className="text-fg-3">—</span>}</td>
      <td className="tabular px-4 py-2.5 font-mono text-xs whitespace-nowrap text-fg-3 sm:pr-5">{entry.ip || '—'}</td>
    </tr>
  )
}

/** The longest period of an export, in days, and its most entries (docs/audit-log.md). */
const EXPORT_MAX_DAYS = 366
const EXPORT_MAX_ROWS = 100_000

/** A local day as a Date at its start; null when invalid. */
function dayStart(day: string): Date | null {
  const bound = dayBound(day, false)
  return bound ? new Date(bound) : null
}

/** A local day (YYYY-MM-DD) of a date. */
function dayOf(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`
}

/** Export of the audit log: a period (both days included), a format, and the list's search and action filter. */
function ExportDialog({ onClose, initial }: { onClose: () => void; initial: { from: string; to: string; q: string; action: string } }) {
  const { t } = useI18n()
  const f = useFormat()
  const today = new Date()
  const [from, setFrom] = useState(initial.from || dayOf(new Date(today.getFullYear(), today.getMonth(), today.getDate() - 29)))
  const [to, setTo] = useState(initial.to || dayOf(today))
  const [format, setFormat] = useState<AuditExportFormat>('csv')
  const start = dayStart(from)
  const end = dayStart(to)
  // The day after the last one, at its start: the server's bound is excluded.
  const after = end ? new Date(end.getFullYear(), end.getMonth(), end.getDate() + 1) : null
  let problem = ''
  if (!start || !after) problem = t('auditExport.periodRequired')
  else if (after <= start) problem = t('auditExport.periodOrder')
  else if (Math.round((after.getTime() - start.getTime()) / 86_400_000) > EXPORT_MAX_DAYS) problem = t('auditExport.periodTooLong', { days: EXPORT_MAX_DAYS })
  const href =
    !problem && start && after
      ? api.auditExportUrl({ format, from: start.toISOString(), to: after.toISOString(), q: initial.q || undefined, action: initial.action || undefined })
      : undefined
  const filtered = Boolean(initial.q || initial.action)
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('auditExport.title')}
      description={t('auditExport.lead', { rows: f.number(EXPORT_MAX_ROWS) })}
      icon={<FileDown className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          {href ? (
            <ButtonAnchor href={href} download variant="primary" onClick={onClose} icon={<FileDown className="size-4" aria-hidden="true" />}>
              {t('auditExport.download')}
            </ButtonAnchor>
          ) : (
            <Button variant="primary" disabled icon={<FileDown className="size-4" aria-hidden="true" />}>
              {t('auditExport.download')}
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('audit.from')}>
            <Input type="date" value={from} max={to || undefined} onChange={(event) => setFrom(event.target.value)} className="tabular" required />
          </Field>
          <Field label={t('audit.to')}>
            <Input type="date" value={to} min={from || undefined} onChange={(event) => setTo(event.target.value)} className="tabular" required />
          </Field>
        </div>
        {problem ? <InlineError>{problem}</InlineError> : null}
        <Segmented
          label={t('auditExport.format')}
          value={format}
          onChange={setFormat}
          options={[
            { value: 'csv', label: 'CSV' },
            { value: 'json', label: 'JSON' },
          ]}
        />
        {filtered ? <Callout>{t('auditExport.filtered')}</Callout> : null}
        <p className="text-13 text-fg-3">{t('auditExport.recorded')}</p>
      </div>
    </Dialog>
  )
}

export function AuditPage() {
  const { t } = useI18n()
  const isAdmin = useIsAdmin()
  useDocumentTitle(t('audit.title'))
  const [params, setParams] = useSearchParams()
  const state = parseParams(params)
  const filters: AuditFilters = {
    page: state.page,
    ...(state.q ? { q: state.q } : {}),
    ...(state.action ? { action: state.action } : {}),
    ...(dayBound(state.from, false) ? { from: dayBound(state.from, false) } : {}),
    ...(dayBound(state.to, true) ? { to: dayBound(state.to, true) } : {}),
  }
  const audit = useAudit(filters, isAdmin)
  const actionId = useId()
  const fromId = useId()
  const toId = useId()
  const set = (patch: Partial<typeof state>) => {
    const next = { ...state, page: 1, ...patch }
    const out: Record<string, string> = {}
    for (const [key, value] of Object.entries(next)) {
      if (key === 'page' ? value !== 1 : value) out[key] = String(value)
    }
    setParams(out, { replace: true })
  }
  const filtered = Boolean(state.q || state.action || state.from || state.to)
  const [exporting, setExporting] = useState(false)

  if (!isAdmin)
    return (
      <>
        <PageHeader title={t('audit.title')} />
        <Card>
          <EmptyState icon={ShieldAlert} title={t('audit.adminsOnly')} />
        </Card>
      </>
    )

  return (
    <>
      <PageHeader
        title={t('audit.title')}
        lead={t('audit.lead')}
        actions={
          <Button onClick={() => setExporting(true)} icon={<FileDown className="size-4" aria-hidden="true" />}>
            {t('auditExport.button')}
          </Button>
        }
      />
      {exporting ? <ExportDialog onClose={() => setExporting(false)} initial={{ from: state.from, to: state.to, q: state.q, action: state.action }} /> : null}
      <div className="mb-4 grid gap-3 md:grid-cols-[minmax(0,1fr)_14rem] xl:grid-cols-[minmax(0,1fr)_14rem_10rem_10rem_auto] xl:items-end">
        <SearchField value={state.q} onChange={(q) => set({ q })} label={t('audit.search')} placeholder={t('audit.searchPlaceholder')} />
        <div>
          <label htmlFor={actionId} className="sr-only">
            {t('audit.action')}
          </label>
          <Select id={actionId} value={state.action} onChange={(event) => set({ action: event.target.value })}>
            <option value="">{t('audit.allActions')}</option>
            {ACTIONS.map((action) => (
              <option key={action} value={action}>
                {`${action}*`}
              </option>
            ))}
          </Select>
        </div>
        <div className="flex items-center gap-2">
          <label htmlFor={fromId} className="shrink-0 text-13 text-fg-3">
            {t('audit.from')}
          </label>
          <Input id={fromId} type="date" value={state.from} max={state.to || undefined} onChange={(event) => set({ from: event.target.value })} className="tabular" />
        </div>
        <div className="flex items-center gap-2">
          <label htmlFor={toId} className="shrink-0 text-13 text-fg-3">
            {t('audit.to')}
          </label>
          <Input id={toId} type="date" value={state.to} min={state.from || undefined} onChange={(event) => set({ to: event.target.value })} className="tabular" />
        </div>
        {filtered ? (
          <Button variant="ghost" onClick={() => setParams({}, { replace: true })}>
            {t('audit.clear')}
          </Button>
        ) : null}
      </div>
      <Card className="overflow-hidden">
        {audit.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={8} />
          </LoadingRegion>
        ) : audit.isError ? (
          <ErrorState error={audit.error} onRetry={() => audit.refetch()} />
        ) : audit.data.items.length === 0 ? (
          <EmptyState icon={ScrollText} title={filtered ? t('audit.emptyFiltered') : t('audit.emptyTitle')} />
        ) : (
          <>
            <div className="scroll-thin overflow-x-auto">
              <table className={cn('w-full text-sm', audit.isPlaceholderData && 'opacity-60')}>
                <caption className="sr-only">{t('audit.title')}</caption>
                <thead>
                  <tr className="border-b border-border text-left text-xs text-fg-3">
                    <th scope="col" className="px-4 py-2 font-medium sm:pl-5">
                      {t('audit.time')}
                    </th>
                    <th scope="col" className="px-4 py-2 font-medium">
                      {t('audit.actor')}
                    </th>
                    <th scope="col" className="px-4 py-2 font-medium">
                      {t('audit.action')}
                    </th>
                    <th scope="col" className="px-4 py-2 font-medium">
                      {t('audit.target')}
                    </th>
                    <th scope="col" className="px-4 py-2 font-medium">
                      {t('audit.details')}
                    </th>
                    <th scope="col" className="px-4 py-2 font-medium sm:pr-5">
                      {t('audit.ip')}
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {audit.data.items.map((entry) => (
                    <EntryRow key={entry.id} entry={entry} />
                  ))}
                </tbody>
              </table>
            </div>
            <Pagination
              page={state.page}
              perPage={AUDIT_PER_PAGE}
              total={audit.data.total}
              onPage={(page) => {
                set({ page })
                window.scrollTo({ top: 0 })
              }}
            />
          </>
        )}
      </Card>
    </>
  )
}
