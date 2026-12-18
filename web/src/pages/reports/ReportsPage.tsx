import { useId, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router'
import { ChartNoAxesColumn, FileDown, Gauge, Printer, Server, Tag, TriangleAlert, ListChecks } from 'lucide-react'
import { api } from '../../lib/api'
import { useHosts, useReport, useTags } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { isValidTag } from '../../lib/filters'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { ReportCounts, ReportDays, ReportFilters, ReportGroup, ReportJob } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Button, ButtonAnchor } from '../../components/ui/Button'
import { Segmented, Select } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'

const PERIODS: ReportDays[] = [7, 30, 90]

function parseFilters(params: URLSearchParams): ReportFilters {
  const days = Number(params.get('days')) as ReportDays
  const tag = params.get('tag')?.trim().toLowerCase()
  const host = Number(params.get('host'))
  return {
    days: PERIODS.includes(days) ? days : 30,
    ...(tag && isValidTag(tag) ? { tag } : {}),
    ...(Number.isInteger(host) && host > 0 ? { host } : {}),
  }
}

/** A rate as a percentage, coloured when it is low; "—" without data. */
function Rate({ value }: { value: number | null }) {
  const f = useFormat()
  if (value === null) return <span className="text-fg-3">—</span>
  return <span className={cn('tabular', value < 0.9 ? 'font-medium text-danger' : value < 0.99 ? 'text-warning' : 'text-fg')}>{f.percent(value)}</span>
}

function CsvLink({ filters, group }: { filters: ReportFilters; group: ReportGroup }) {
  const { t } = useI18n()
  return (
    <ButtonAnchor
      href={api.reportCsvUrl(filters, group)}
      download
      variant="ghost"
      size="xs"
      icon={<FileDown className="size-4" aria-hidden="true" />}
      className="print:hidden"
      aria-label={t('reports.csvOf', { group: t(`reports.group.${group}`) })}
    >
      {t('reports.csv')}
    </ButtonAnchor>
  )
}

function Totals({ totals }: { totals: ReportCounts }) {
  const { t } = useI18n()
  const f = useFormat()
  const items: { label: string; value: ReactNode }[] = [
    { label: t('reports.runs'), value: f.number(totals.runs) },
    { label: t('reports.successRate'), value: <Rate value={totals.success_rate} /> },
    { label: t('reports.onTimeRate'), value: <Rate value={totals.on_time_rate} /> },
    { label: t('reports.failed'), value: <span className={cn(totals.failed > 0 && 'text-danger')}>{f.number(totals.failed)}</span> },
    { label: t('reports.missed'), value: <span className={cn(totals.missed > 0 && 'text-warning')}>{f.number(totals.missed)}</span> },
  ]
  return (
    <dl className="grid grid-cols-2 overflow-hidden rounded-xl border border-border bg-border sm:grid-cols-5 [&>div]:bg-surface" style={{ gap: 1 }}>
      {items.map(({ label, value }) => (
        <div key={label} className="min-w-0 px-4 py-3.5 sm:px-5">
          <dt className="truncate text-xs text-fg-3">{label}</dt>
          <dd className="tabular mt-1 text-xl font-semibold tracking-tight text-fg">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

interface Column<T> {
  key: string
  label: string
  render: (row: T) => ReactNode
  numeric?: boolean
}

function Table<T>({ caption, rows, columns, rowKey }: { caption: string; rows: T[]; columns: Column<T>[]; rowKey: (row: T) => string | number }) {
  const { t } = useI18n()
  if (!rows.length) return <p className="px-4 py-6 text-center text-sm text-fg-3 sm:px-5">{t('reports.noData')}</p>
  return (
    <div className="scroll-thin overflow-x-auto">
      <table className="w-full text-sm">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr className="border-b border-border text-left text-xs text-fg-3">
            {columns.map((column) => (
              <th key={column.key} scope="col" className={cn('px-4 py-2 font-medium whitespace-nowrap first:pl-4 sm:first:pl-5', column.numeric && 'text-right')}>
                {column.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((row) => (
            <tr key={rowKey(row)} className="break-inside-avoid">
              {columns.map((column) => (
                <td key={column.key} className={cn('px-4 py-2.5 first:pl-4 sm:first:pl-5', column.numeric ? 'tabular text-right whitespace-nowrap' : 'min-w-0')}>
                  {column.render(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function useCountColumns<T extends ReportCounts>(): Column<T>[] {
  const { t } = useI18n()
  const f = useFormat()
  return [
    { key: 'runs', label: t('reports.runs'), numeric: true, render: (row) => f.number(row.runs) },
    { key: 'success', label: t('reports.successRate'), numeric: true, render: (row) => <Rate value={row.success_rate} /> },
    { key: 'ontime', label: t('reports.onTimeRate'), numeric: true, render: (row) => <Rate value={row.on_time_rate} /> },
    { key: 'failed', label: t('reports.failed'), numeric: true, render: (row) => <span className={cn(row.failed > 0 && 'text-danger')}>{f.number(row.failed)}</span> },
    { key: 'missed', label: t('reports.missed'), numeric: true, render: (row) => <span className={cn(row.missed > 0 && 'text-warning')}>{f.number(row.missed)}</span> },
  ]
}

function JobName({ job }: { job: ReportJob }) {
  const { t } = useI18n()
  return (
    <span className="block min-w-40">
      <Link to={`/jobs/${job.job_id}`} className="font-medium text-fg hover:underline" translate="no">
        {job.label}
      </Link>
      <span className="block text-xs text-fg-3" translate="no">
        {job.push ? t('checks.hostName') : job.hostname}
        {job.removed ? ` · ${t('reports.removed')}` : ''}
      </span>
    </span>
  )
}

/** A short ranked list: the slowest jobs or those that failed most. */
function Ranking({ id, title, icon, jobs, value }: { id: string; title: string; icon: ReactNode; jobs: ReportJob[]; value: (job: ReportJob) => ReactNode }) {
  const { t } = useI18n()
  return (
    <Panel id={id} title={title} icon={icon} bodyClassName="p-0 sm:p-0" className="break-inside-avoid">
      {jobs.length === 0 ? (
        <p className="px-4 py-6 text-center text-sm text-fg-3 sm:px-5">{t('reports.noData')}</p>
      ) : (
        <ol className="divide-y divide-border">
          {jobs.map((job, index) => (
            <li key={job.job_id} className="flex items-center gap-3 px-4 py-2.5 sm:px-5">
              <span className="tabular w-5 shrink-0 text-xs text-fg-3">{index + 1}</span>
              <div className="min-w-0 flex-1">
                <JobName job={job} />
              </div>
              <span className="tabular shrink-0 text-right text-13 text-fg-2">{value(job)}</span>
            </li>
          ))}
        </ol>
      )}
    </Panel>
  )
}

export function ReportsPage() {
  const { t, tn } = useI18n()
  const f = useFormat()
  useDocumentTitle(t('reports.title'))
  const [params, setParams] = useSearchParams()
  const filters = parseFilters(params)
  const report = useReport(filters)
  const hosts = useHosts()
  const tags = useTags()
  const tagId = useId()
  const hostId = useId()
  const countColumns = useCountColumns()
  const set = (patch: Partial<ReportFilters>) => {
    const next = { ...filters, ...patch }
    const out: Record<string, string> = {}
    if (next.days !== 30) out.days = String(next.days)
    if (next.tag) out.tag = next.tag
    if (next.host) out.host = String(next.host)
    setParams(out, { replace: true })
  }

  const data = report.data
  return (
    <>
      <PageHeader
        title={t('reports.title')}
        lead={t('reports.lead')}
        actions={
          <Button className="print:hidden" onClick={() => window.print()} icon={<Printer className="size-4" aria-hidden="true" />}>
            {t('reports.print')}
          </Button>
        }
      />
      <div className="mb-5 flex flex-col gap-3 print:hidden md:flex-row md:items-center">
        <Segmented
          label={t('reports.period')}
          value={String(filters.days) as `${ReportDays}`}
          options={PERIODS.map((days) => ({ value: String(days) as `${ReportDays}`, label: tn('reports.days', days) }))}
          onChange={(value) => set({ days: Number(value) as ReportDays })}
        />
        <div className="flex flex-1 flex-col gap-3 sm:flex-row">
          <label htmlFor={tagId} className="sr-only">
            {t('tags.tag')}
          </label>
          <Select id={tagId} value={filters.tag ?? ''} onChange={(event) => set({ tag: event.target.value || undefined })} wrapperClassName="sm:w-56">
            <option value="">{t('tags.all')}</option>
            {(tags.data ?? []).map((tag) => (
              <option key={tag.tag} value={tag.tag}>
                {tag.tag}
              </option>
            ))}
          </Select>
          <label htmlFor={hostId} className="sr-only">
            {t('job.host')}
          </label>
          <Select
            id={hostId}
            value={filters.host ? String(filters.host) : ''}
            onChange={(event) => set({ host: Number(event.target.value) || undefined })}
            wrapperClassName="sm:w-56"
          >
            <option value="">{t('reports.allHosts')}</option>
            {(hosts.data ?? []).map((host) => (
              <option key={host.id} value={host.id}>
                {host.hostname}
              </option>
            ))}
          </Select>
        </div>
      </div>

      {report.isPending ? (
        <LoadingRegion label={t('common.loading')} className="space-y-5">
          <Skeleton className="h-20 rounded-xl" />
          <Skeleton className="h-72 rounded-xl" />
        </LoadingRegion>
      ) : report.isError ? (
        <Card>
          <ErrorState error={report.error} onRetry={() => report.refetch()} />
        </Card>
      ) : !data || data.jobs.length === 0 ? (
        <Card>
          <EmptyState icon={ChartNoAxesColumn} title={t('reports.emptyTitle')} body={t('reports.emptyBody')} />
        </Card>
      ) : (
        <div className="space-y-5">
          <p className="text-13 text-fg-3">
            {t('reports.range', { from: f.shortDateTime(data.from), to: f.shortDateTime(data.to) })}
            {filters.tag ? ` · ${t('reports.tagged', { tag: filters.tag })}` : ''}
            {filters.host ? ` · ${hosts.data?.find((h) => h.id === filters.host)?.hostname ?? ''}` : ''}
          </p>
          {data.retention_days < data.days ? <Callout tone="warning">{t('reports.retention', { days: data.retention_days })}</Callout> : null}
          <Totals totals={data.totals} />
          <p className="text-xs text-fg-3">{t('reports.ratesHelp')}</p>
          <div className="grid gap-5 lg:grid-cols-2">
            <Ranking id="slowest" title={t('reports.slowest')} icon={<Gauge className="size-4" aria-hidden="true" />} jobs={data.slowest} value={(job) => t('reports.p95', { duration: f.duration(job.p95_ms) })} />
            <Ranking
              id="most-failing"
              title={t('reports.mostFailing')}
              icon={<TriangleAlert className="size-4" aria-hidden="true" />}
              jobs={data.most_failing}
              value={(job) => tn('reports.problems', job.failed + job.missed)}
            />
          </div>
          <Panel id="by-job" title={t('reports.byJob')} icon={<ListChecks className="size-4" aria-hidden="true" />} actions={<CsvLink filters={filters} group="jobs" />} bodyClassName="p-0 sm:p-0">
            <Table
              caption={t('reports.byJob')}
              rows={data.jobs}
              rowKey={(row) => row.job_id}
              columns={[
                { key: 'job', label: t('reports.job'), render: (row) => <JobName job={row} /> },
                ...countColumns,
                { key: 'median', label: t('reports.median'), numeric: true, render: (row) => (row.median_ms !== null ? f.duration(row.median_ms) : '—') },
                { key: 'p95', label: 'p95', numeric: true, render: (row) => (row.p95_ms !== null ? f.duration(row.p95_ms) : '—') },
              ]}
            />
          </Panel>
          <div className="grid gap-5 xl:grid-cols-2">
            <Panel id="by-host" title={t('reports.byHost')} icon={<Server className="size-4" aria-hidden="true" />} actions={<CsvLink filters={filters} group="hosts" />} bodyClassName="p-0 sm:p-0">
              <Table
                caption={t('reports.byHost')}
                rows={data.hosts}
                rowKey={(row) => row.host_id}
                columns={[
                  {
                    key: 'host',
                    label: t('job.host'),
                    render: (row) => (
                      <span translate="no" className="font-medium whitespace-nowrap text-fg">
                        {row.key}
                      </span>
                    ),
                  },
                  { key: 'jobs', label: t('nav.jobs'), numeric: true, render: (row) => f.number(row.jobs) },
                  ...countColumns,
                ]}
              />
            </Panel>
            <Panel id="by-tag" title={t('reports.byTag')} icon={<Tag className="size-4" aria-hidden="true" />} actions={<CsvLink filters={filters} group="tags" />} bodyClassName="p-0 sm:p-0">
              <Table
                caption={t('reports.byTag')}
                rows={data.tags}
                rowKey={(row) => row.key}
                columns={[
                  {
                    key: 'tag',
                    label: t('tags.tag'),
                    render: (row) => (
                      <span translate="no" className="font-mono text-13 text-fg">
                        {row.key}
                      </span>
                    ),
                  },
                  { key: 'jobs', label: t('nav.jobs'), numeric: true, render: (row) => f.number(row.jobs) },
                  ...countColumns,
                ]}
              />
            </Panel>
          </div>
        </div>
      )}
    </>
  )
}
