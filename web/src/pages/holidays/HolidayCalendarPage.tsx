import { useState, type ChangeEvent, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarOff, FileSearch, FileUp, ListChecks, Pencil, Plus, Snowflake, Trash2, X } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage, isNotFound } from '../../lib/errors'
import { useHolidayCalendar } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useCan, useSessionTeams } from '../../lib/session'
import { HOLIDAY_LIMITS, entryProblem, formatEntrySpan, holidayDays, splitEntries } from '../../lib/holidays'
import { useI18n } from '../../i18n/useI18n'
import type { HolidayCalendar, HolidayEntry, HolidayImportResult, HolidayKind } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Detail, DetailList, Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button, ButtonLink, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Segmented, Switch } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { HolidayCalendarDialog } from '../../components/holidays/HolidayCalendarDialog'

/** Adds an entry, or changes one (entry given). */
function EntryForm({ calendar, entry, onDone }: { calendar: HolidayCalendar; entry?: HolidayEntry; onDone: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [kind, setKind] = useState<HolidayKind>(entry?.kind ?? 'holiday')
  const [label, setLabel] = useState(entry?.label ?? '')
  const [start, setStart] = useState(entry?.start ?? '')
  const [end, setEnd] = useState(entry && (entry.kind === 'freeze' || entry.end !== entry.start) ? entry.end : '')
  const [error, setError] = useState<string | null>(null)
  const save = useMutation({
    mutationFn: () => {
      const body = { kind, label: label.trim(), start, end: end || start }
      return entry ? api.updateHolidayEntry(calendar.id, entry.id, body) : api.addHolidayEntry(calendar.id, body)
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(entry ? t('holidays.entrySaved') : t('holidays.entryAdded'), 'success')
      onDone()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!label.trim()) return setError(t('holidays.labelRequired'))
    if ([...label.trim()].length > HOLIDAY_LIMITS.labelMax) return setError(t('slo.tooLong', { max: HOLIDAY_LIMITS.labelMax }))
    if (kind === 'freeze' && !end) return setError(t('holidays.problem.dates'))
    const problem = entryProblem(kind, start, end)
    if (problem) return setError(t(`holidays.problem.${problem}`, { days: HOLIDAY_LIMITS.spanDays, min: HOLIDAY_LIMITS.minYear, max: HOLIDAY_LIMITS.maxYear }))
    setError(null)
    save.mutate()
  }
  const type = kind === 'holiday' ? 'date' : 'datetime-local'
  return (
    <form onSubmit={submit} className="space-y-3 rounded-lg border border-border bg-surface-2/40 p-3 sm:p-4" noValidate aria-label={entry ? t('holidays.editEntry') : t('holidays.addEntry')}>
      {entry ? null : (
        <Segmented<HolidayKind>
          label={t('holidays.kind')}
          value={kind}
          onChange={(k) => {
            setKind(k)
            setStart('')
            setEnd('')
          }}
          options={[
            { value: 'holiday', label: t('holidays.kind.holiday'), icon: CalendarOff },
            { value: 'freeze', label: t('holidays.kind.freeze'), icon: Snowflake },
          ]}
        />
      )}
      <div className="grid gap-3 sm:grid-cols-3">
        <Field label={t('holidays.label')}>
          <Input name="label" value={label} maxLength={HOLIDAY_LIMITS.labelMax} onChange={(event) => setLabel(event.target.value)} />
        </Field>
        <Field label={kind === 'holiday' ? t('holidays.firstDay') : t('holidays.freezeStart')}>
          <Input name="start" type={type} value={start} onChange={(event) => setStart(event.target.value)} />
        </Field>
        <Field label={kind === 'holiday' ? t('holidays.lastDay') : t('holidays.freezeEnd')} optional={kind === 'holiday' ? t('common.optional') : undefined}>
          <Input name="end" type={type} value={end} min={start || undefined} onChange={(event) => setEnd(event.target.value)} />
        </Field>
      </div>
      <p className="text-xs text-fg-3">{t('holidays.inZone', { zone: calendar.timezone })}</p>
      {error ? <InlineError>{error}</InlineError> : null}
      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" size="sm" loading={save.isPending}>
          {entry ? t('common.save') : t('holidays.addEntry')}
        </Button>
        <Button size="sm" onClick={onDone}>
          {t('common.cancel')}
        </Button>
      </div>
    </form>
  )
}

function EntryList({ calendar, entries, canEdit, empty }: { calendar: HolidayCalendar; entries: HolidayEntry[]; canEdit: boolean; empty: string }) {
  const { t, tn, locale } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<number | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteHolidayEntry(calendar.id, id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(t('holidays.entryDeleted'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  if (!entries.length) return <p className="text-sm text-fg-3">{empty}</p>
  return (
    <ul className="-my-2 divide-y divide-border">
      {entries.map((e) =>
        editing === e.id ? (
          <li key={e.id} className="py-2">
            <EntryForm calendar={calendar} entry={e} onDone={() => setEditing(null)} />
          </li>
        ) : (
          <li key={e.id} className="flex min-w-0 items-center gap-3 py-2">
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm font-medium text-fg">{e.label}</p>
              <p className="text-xs text-fg-3">
                <span className="tabular">{formatEntrySpan(e, locale)}</span>
                {e.kind === 'holiday' && holidayDays(e) > 1 ? ` · ${tn('holidays.days', holidayDays(e))}` : ''}
                {e.source === 'ical' ? ` · ${t('holidays.imported')}` : ''}
              </p>
            </div>
            {canEdit ? (
              <div className="flex shrink-0 gap-1">
                <IconButton label={t('holidays.editEntryOf', { label: e.label })} onClick={() => setEditing(e.id)}>
                  <Pencil className="size-4" aria-hidden="true" />
                </IconButton>
                <IconButton label={t('holidays.deleteEntryOf', { label: e.label })} onClick={() => remove.mutate(e.id)} disabled={remove.isPending}>
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              </div>
            ) : null}
          </li>
        ),
      )}
    </ul>
  )
}

/** Uploads an iCalendar file: a preview first, then the import. */
function ImportPanel({ calendar }: { calendar: HolidayCalendar }) {
  const { t, tn, locale } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [content, setContent] = useState<string | null>(null)
  const [fileName, setFileName] = useState('')
  const [fileError, setFileError] = useState<string | null>(null)
  const [replace, setReplace] = useState(false)
  const [preview, setPreview] = useState<HolidayImportResult | null>(null)
  const check = useMutation({
    mutationFn: (text: string) => api.importHolidays(calendar.id, { content: text, dry_run: true }),
    onSuccess: setPreview,
  })
  const run = useMutation({
    mutationFn: () => api.importHolidays(calendar.id, { content: content ?? '', replace }),
    onSuccess: (res) => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(tn('holidays.importedCount', res.added), 'success')
      setContent(null)
      setPreview(null)
      setFileName('')
    },
  })
  const choose = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    event.target.value = ''
    setPreview(null)
    check.reset()
    run.reset()
    if (!file) return
    setFileName(file.name)
    if (file.size > HOLIDAY_LIMITS.fileMax) {
      setContent(null)
      setFileError(t('holidays.fileTooLarge', { max: HOLIDAY_LIMITS.fileMax >> 10 }))
      return
    }
    setFileError(null)
    const text = await file.text()
    setContent(text)
    check.mutate(text)
  }
  const reasons = preview ? Object.entries(preview.skipped_reasons).filter(([, n]) => n > 0) : []
  return (
    <Panel id="import" title={t('holidays.importTitle')} description={t('holidays.importLead')} icon={<FileUp className="size-4" aria-hidden="true" />}>
      <div className="space-y-4">
        <label className="inline-flex cursor-pointer items-center gap-2 rounded-md border border-border-strong bg-surface px-3 py-1.5 text-sm font-medium text-fg hover:bg-surface-2 focus-within:ring-2 focus-within:ring-accent">
          <FileUp className="size-4" aria-hidden="true" />
          {t('holidays.chooseFile')}
          <input type="file" accept=".ics,text/calendar" className="sr-only" onChange={(event) => void choose(event)} aria-label={t('holidays.chooseFile')} />
        </label>
        {fileName ? (
          <p className="text-13 text-fg-2" translate="no">
            {fileName}
          </p>
        ) : null}
        {fileError ? <InlineError>{fileError}</InlineError> : null}
        {check.isPending ? <Skeleton className="h-16 w-full" /> : null}
        {check.isError ? <InlineError>{errorMessage(check.error, t)}</InlineError> : null}
        {preview ? (
          <div className="space-y-3">
            <p className="text-sm text-fg">
              {tn('holidays.previewCount', preview.holidays.length)} · {tn('holidays.eventCount', preview.events)}
            </p>
            {reasons.length ? (
              <Callout tone="warning">
                {tn('holidays.skippedCount', preview.skipped)}: {reasons.map(([r, n]) => `${t(`holidays.reason.${r}` as 'holidays.reason.invalid')} (${n})`).join(', ')}
              </Callout>
            ) : null}
            {preview.holidays.length ? (
              <div className="max-h-64 overflow-auto rounded-md border border-border">
                <table className="w-full text-13">
                  <caption className="sr-only">{t('holidays.previewTitle')}</caption>
                  <thead className="sticky top-0 bg-surface-2 text-left text-xs text-fg-3">
                    <tr>
                      <th scope="col" className="px-3 py-1.5 font-medium">
                        {t('holidays.when')}
                      </th>
                      <th scope="col" className="px-3 py-1.5 font-medium">
                        {t('holidays.label')}
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {preview.holidays.map((h) => (
                      <tr key={`${h.start}-${h.end}-${h.label}`}>
                        <td className="tabular px-3 py-1.5 whitespace-nowrap text-fg-2">{formatEntrySpan({ kind: 'holiday', ...h }, locale)}</td>
                        <td className="px-3 py-1.5 text-fg">{h.label}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : null}
            <Switch checked={replace} onChange={setReplace} label={t('holidays.replace')} description={t('holidays.replaceHelp')} />
            {run.isError ? <InlineError>{errorMessage(run.error, t)}</InlineError> : null}
            <Button variant="primary" onClick={() => run.mutate()} loading={run.isPending} disabled={!preview.holidays.length && !replace}>
              {tn('holidays.importButton', preview.holidays.length)}
            </Button>
          </div>
        ) : null}
      </div>
    </Panel>
  )
}

function JobsPanel({ calendar, canEdit }: { calendar: HolidayCalendar; canEdit: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const detach = useMutation({
    mutationFn: (job: number) => api.detachHolidayJob(calendar.id, job),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(t('holidays.detached'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  return (
    <Panel id="jobs" title={t('holidays.jobsTitle')} description={t('holidays.jobsLead')} icon={<ListChecks className="size-4" aria-hidden="true" />}>
      {calendar.jobs.length ? (
        <ul className="-my-2 divide-y divide-border">
          {calendar.jobs.map((j) => (
            <li key={j.id} className="flex min-w-0 items-center gap-3 py-2">
              <div className="min-w-0 flex-1">
                <Link to={`/jobs/${j.id}`} className="block truncate text-sm font-medium text-fg hover:underline" translate="no">
                  {j.label}
                </Link>
                <p className="truncate text-xs text-fg-3" translate="no">
                  {j.hostname}
                </p>
              </div>
              {canEdit ? (
                <IconButton label={t('holidays.detachJob', { job: j.label })} onClick={() => detach.mutate(j.id)} disabled={detach.isPending}>
                  <X className="size-4" aria-hidden="true" />
                </IconButton>
              ) : null}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-3">{t('holidays.noJobs')}</p>
      )}
    </Panel>
  )
}

/** A holiday calendar: its holidays and freeze periods, an iCalendar import, and what it covers. */
export function HolidayCalendarPage() {
  const { t } = useI18n()
  const id = Number(useParams().id)
  const calendar = useHolidayCalendar(id)
  useDocumentTitle(calendar.data?.name ?? t('holidays.title'))
  const canEdit = useCan(calendar.data?.team_id, 'editor')
  const teams = useSessionTeams()
  const navigate = useNavigate()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<number | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [adding, setAdding] = useState(false)
  const remove = useMutation({
    mutationFn: () => api.deleteHolidayCalendar(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(t('holidays.deleted'), 'success')
      void navigate('/holidays')
    },
  })
  const back = { to: '/holidays', label: t('holidays.title') }
  if (calendar.isPending) {
    return (
      <>
        <PageHeader title={<Skeleton className="h-7 w-56" />} back={back} />
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={4} />
          </LoadingRegion>
        </Card>
      </>
    )
  }
  if (calendar.isError) {
    return (
      <>
        <PageHeader title={t('holidays.title')} back={back} />
        <Card>
          {isNotFound(calendar.error) ? (
            <EmptyState icon={FileSearch} title={t('holidays.notFound')} action={<ButtonLink to="/holidays">{t('holidays.title')}</ButtonLink>} />
          ) : (
            <ErrorState error={calendar.error} onRetry={() => calendar.refetch()} />
          )}
        </Card>
      </>
    )
  }
  const data = calendar.data
  const { holidays, freezes } = splitEntries(data.entries ?? [])
  return (
    <>
      <PageHeader
        title={data.name}
        back={back}
        leading={<CalendarOff className="size-6 text-fg-3" aria-hidden="true" />}
        lead={data.description || undefined}
        actions={
          canEdit ? (
            <>
              <Button icon={<Pencil className="size-4" aria-hidden="true" />} onClick={() => setEditing(Date.now())}>
                {t('holidays.edit')}
              </Button>
              <Button
                variant="danger"
                icon={<Trash2 className="size-4" aria-hidden="true" />}
                onClick={() => {
                  remove.reset()
                  setDeleting(true)
                }}
              >
                {t('holidays.delete')}
              </Button>
            </>
          ) : undefined
        }
      />
      <div className="space-y-5">
        <Card className="p-4 sm:p-5">
          <DetailList className="sm:grid-cols-4">
            <Detail label={t('holidays.timezone')}>
              <span translate="no">{data.timezone}</span>
            </Detail>
            <Detail label={t('teams.team')}>{teams.find((x) => x.id === data.team_id)?.name ?? '—'}</Detail>
            <Detail label={t('holidays.tags')}>
              {data.tags.length ? (
                <span className="flex flex-wrap gap-1">
                  {data.tags.map((tag) => (
                    <Badge key={tag} tone="neutral">
                      {tag}
                    </Badge>
                  ))}
                </span>
              ) : (
                '—'
              )}
            </Detail>
            <Detail label={t('holidays.alertFreeze')}>{data.alert_freeze ? t('holidays.alertsOn') : t('holidays.alertsOff')}</Detail>
          </DetailList>
        </Card>
        <Panel
          id="entries"
          title={t('holidays.entriesTitle')}
          description={t('holidays.entriesLead', { zone: data.timezone })}
          icon={<CalendarOff className="size-4" aria-hidden="true" />}
          actions={
            canEdit && !adding ? (
              <Button size="sm" icon={<Plus className="size-4" aria-hidden="true" />} onClick={() => setAdding(true)}>
                {t('holidays.addEntry')}
              </Button>
            ) : undefined
          }
        >
          <div className="space-y-5">
            {adding ? <EntryForm calendar={data} onDone={() => setAdding(false)} /> : null}
            <section aria-labelledby="holidays-heading">
              <h3 id="holidays-heading" className="mb-2 text-13 font-medium text-fg">
                {t('holidays.holidaysHeading')}
              </h3>
              <EntryList calendar={data} entries={holidays} canEdit={canEdit} empty={t('holidays.noHolidays')} />
            </section>
            <section aria-labelledby="freezes-heading">
              <h3 id="freezes-heading" className="mb-2 text-13 font-medium text-fg">
                {t('holidays.freezesHeading')}
              </h3>
              <EntryList calendar={data} entries={freezes} canEdit={canEdit} empty={t('holidays.noFreezes')} />
            </section>
          </div>
        </Panel>
        <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-2">
          {canEdit ? <ImportPanel calendar={data} /> : null}
          <JobsPanel calendar={data} canEdit={canEdit} />
        </div>
      </div>
      {editing !== null ? <HolidayCalendarDialog key={editing} calendar={data} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting}
        title={t('holidays.deleteTitle')}
        body={t('holidays.deleteBody', { name: data.name })}
        confirmLabel={t('holidays.delete')}
        onConfirm={() => remove.mutate()}
        onClose={() => setDeleting(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
