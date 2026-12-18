import { useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Archive, Brush, HardDrive, ListChecks, Server, Trash2 } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useAllJobs, useStorage, useTags } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useIsAdmin } from '../../lib/session'
import { isValidTag, normalizeTag } from '../../lib/filters'
import { RETENTION } from '../../lib/limits'
import { useI18n } from '../../i18n/useI18n'
import type { RetentionRule, RetentionRuleInput, Storage, StorageUsage } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, Input, Segmented, Select } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

function Tiles({ data }: { data: Storage }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const since = (value: string | null) => (value ? <RelativeTime value={value} /> : t('common.never'))
  const items: { label: string; value: ReactNode; note?: ReactNode }[] = [
    { label: t('storage.database'), value: f.bytes(data.database_bytes), note: t('storage.free', { size: f.bytes(data.free_bytes) }) },
    { label: t('storage.wal'), value: f.bytes(data.wal_bytes) },
    { label: t('storage.backups'), value: f.bytes(data.backups_bytes), note: tn('storage.backupCount', data.backups) },
    { label: t('storage.runs'), value: f.number(data.runs), note: <>{t('storage.oldest')} {since(data.oldest_run_at)}</> },
    { label: t('storage.output'), value: f.bytes(data.output_bytes) },
    { label: t('storage.alerts'), value: f.number(data.alerts), note: <>{t('storage.oldest')} {since(data.oldest_alert_at)}</> },
    { label: t('storage.incidents'), value: f.number(data.incidents) },
    { label: t('storage.audit'), value: f.number(data.audit_entries), note: <>{t('storage.oldest')} {since(data.oldest_audit_at)}</> },
  ]
  return (
    <dl className="grid grid-cols-2 overflow-hidden rounded-xl border border-border bg-border sm:grid-cols-4 [&>div]:bg-surface" style={{ gap: 1 }}>
      {items.map(({ label, value, note }) => (
        <div key={label} className="min-w-0 px-4 py-3.5 sm:px-5">
          <dt className="truncate text-xs text-fg-3">{label}</dt>
          <dd className="tabular mt-1 text-xl font-semibold tracking-tight text-fg">{value}</dd>
          {note ? <dd className="mt-0.5 truncate text-xs text-fg-3">{note}</dd> : null}
        </div>
      ))}
    </dl>
  )
}

function UsageTable({ rows, kind }: { rows: StorageUsage[]; kind: 'host' | 'job' }) {
  const { t } = useI18n()
  const f = useFormat()
  if (!rows.length) return <p className="px-4 py-6 text-center text-sm text-fg-3 sm:px-5">{t('reports.noData')}</p>
  return (
    <div className="scroll-thin overflow-x-auto">
      <table className="w-full text-sm">
        <caption className="sr-only">{kind === 'host' ? t('storage.byHost') : t('storage.topJobs')}</caption>
        <thead>
          <tr className="border-b border-border text-left text-xs text-fg-3">
            <th scope="col" className="px-4 py-2 font-medium sm:pl-5">
              {kind === 'host' ? t('job.host') : t('reports.job')}
            </th>
            <th scope="col" className="px-4 py-2 text-right font-medium">
              {t('storage.runs')}
            </th>
            <th scope="col" className="px-4 py-2 text-right font-medium">
              {t('storage.output')}
            </th>
            <th scope="col" className="px-4 py-2 text-right font-medium sm:pr-5">
              {t('storage.oldestRun')}
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-border">
          {rows.map((row) => (
            <tr key={kind === 'host' ? row.host_id : row.job_id}>
              <td className="px-4 py-2.5 sm:pl-5">
                {kind === 'host' ? (
                  <Link to={`/hosts/${row.host_id}`} className="font-medium text-fg hover:underline" translate="no">
                    {row.hostname}
                  </Link>
                ) : (
                  <>
                    <Link to={`/jobs/${row.job_id}`} className="font-medium text-fg hover:underline" translate="no">
                      {row.label}
                    </Link>
                    <span className="block text-xs text-fg-3" translate="no">
                      {row.hostname}
                    </span>
                  </>
                )}
              </td>
              <td className="tabular px-4 py-2.5 text-right">{f.number(row.runs)}</td>
              <td className="tabular px-4 py-2.5 text-right">{f.bytes(row.output_bytes)}</td>
              <td className="tabular px-4 py-2.5 text-right whitespace-nowrap text-fg-3 sm:pr-5">
                {row.oldest_run_at ? <RelativeTime value={row.oldest_run_at} /> : '—'}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function RuleForm() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const jobs = useAllJobs()
  const tags = useTags()
  const [scope, setScope] = useState<'job' | 'tag'>('tag')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formKey, setFormKey] = useState(0)
  const create = useMutation({
    mutationFn: (body: RetentionRuleInput) => api.createRetentionRule(body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.storage })
      setFormKey((k) => k + 1)
      toast.show(t('storage.ruleSaved'), 'success')
    },
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const days = Number(form.get('days'))
    const tag = normalizeTag(String(form.get('tag') ?? ''))
    const job = Number(form.get('job_id'))
    const found: Record<string, string> = {}
    if (scope === 'tag' && !isValidTag(tag)) found.tag = tag ? t('tags.invalid', { max: 32 }) : t('channels.required')
    if (scope === 'job' && !job) found.job_id = t('channels.required')
    if (!Number.isInteger(days) || days < RETENTION.min || days > RETENTION.max) found.days = t('settings.range', RETENTION)
    setErrors(found)
    if (Object.keys(found).length) return
    create.mutate(scope === 'job' ? { scope, job_id: job, days } : { scope, tag, days })
  }
  return (
    <form key={formKey} onSubmit={submit} className="space-y-3 border-t border-border px-4 py-4 sm:px-5" noValidate>
      <p className="text-13 font-medium text-fg">{t('storage.addRule')}</p>
      <Segmented
        label={t('storage.ruleScope')}
        value={scope}
        onChange={setScope}
        size="sm"
        options={[
          { value: 'tag', label: t('storage.scope.tag') },
          { value: 'job', label: t('storage.scope.job') },
        ]}
      />
      <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_9rem_auto] sm:items-start">
        {scope === 'tag' ? (
          <Field label={t('tags.tag')} error={errors.tag}>
            <Input name="tag" list="retention-tags" autoComplete="off" spellCheck={false} className="font-mono" />
          </Field>
        ) : (
          <Field label={t('reports.job')} error={errors.job_id}>
            <Select name="job_id" defaultValue="">
              <option value="">{t('escalation.pick')}</option>
              {(jobs.data ?? []).map((job) => (
                <option key={job.id} value={job.id}>
                  {job.type === 'push' ? job.label : `${job.label} · ${job.hostname}`}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <Field label={t('settings.days')} error={errors.days}>
          <Input name="days" type="number" inputMode="numeric" min={RETENTION.min} max={RETENTION.max} defaultValue={90} className="tabular" autoComplete="off" />
        </Field>
        <Button type="submit" variant="primary" loading={create.isPending} className="sm:mt-6.5">
          {t('storage.saveRule')}
        </Button>
      </div>
      <datalist id="retention-tags">
        {(tags.data ?? []).map((tag) => (
          <option key={tag.tag} value={tag.tag} />
        ))}
      </datalist>
      <p className="text-xs text-fg-3">{t('storage.ruleHelp')}</p>
      {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
    </form>
  )
}

function Rules({ data, isAdmin }: { data: Storage; isAdmin: boolean }) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [deleting, setDeleting] = useState<RetentionRule | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteRetentionRule(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.storage })
      setDeleting(null)
      toast.show(t('storage.ruleDeleted'), 'success')
    },
  })
  const name = (rule: RetentionRule) => (rule.scope === 'tag' ? rule.tag : (rule.job?.label ?? `#${rule.job_id}`))
  return (
    <Panel
      id="retention"
      title={t('storage.retention')}
      description={t('storage.retentionLead', { days: data.retention_days })}
      icon={<Archive className="size-4" aria-hidden="true" />}
      bodyClassName="p-0 sm:p-0"
    >
      {data.rules.length === 0 ? (
        <p className="px-4 py-5 text-sm text-fg-3 sm:px-5">{t('storage.noRules')}</p>
      ) : (
        <ul className="divide-y divide-border">
          {data.rules.map((rule) => (
            <li key={rule.id} className="flex items-center gap-3 px-4 py-3 sm:px-5">
              {rule.scope === 'tag' ? <span className="shrink-0 text-xs text-fg-3">{t('storage.scope.tag')}</span> : null}
              <div className="min-w-0 flex-1">
                {rule.scope === 'job' && rule.job ? (
                  <Link to={`/jobs/${rule.job.id}`} className="font-medium text-fg hover:underline" translate="no">
                    {rule.job.label}
                    <span className="ml-1.5 text-xs font-normal text-fg-3">{rule.job.hostname}</span>
                  </Link>
                ) : (
                  <span className="font-mono text-13 font-medium text-fg" translate="no">
                    {name(rule)}
                  </span>
                )}
              </div>
              <span className="tabular shrink-0 text-13 text-fg-2">{tn('storage.keepDays', rule.days)}</span>
              {isAdmin ? (
                <IconButton
                  label={t('storage.deleteRule', { name: name(rule) })}
                  size="sm"
                  onClick={() => {
                    remove.reset()
                    setDeleting(rule)
                  }}
                  className="hover:bg-danger-soft hover:text-danger"
                >
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      {isAdmin ? <RuleForm /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('storage.deleteRuleTitle', { name: deleting ? name(deleting) : '' })}
        body={t('storage.deleteRuleBody', { days: data.retention_days })}
        confirmLabel={t('common.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}

function CleanButton() {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [vacuum, setVacuum] = useState(false)
  const clean = useMutation({
    mutationFn: () => api.cleanStorage(vacuum),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: keys.storage })
      setOpen(false)
      toast.show(result?.vacuumed ? tn('storage.cleanedVacuum', result.deleted_runs) : tn('storage.cleaned', result?.deleted_runs ?? 0), 'success')
    },
  })
  const error = clean.error instanceof ApiError && clean.error.status === 409 ? t('storage.cleanBusy') : clean.isError ? errorMessage(clean.error, t) : null
  return (
    <>
      <Button
        icon={<Brush className="size-4" aria-hidden="true" />}
        onClick={() => {
          clean.reset()
          setVacuum(false)
          setOpen(true)
        }}
      >
        {t('storage.clean')}
      </Button>
      <ConfirmDialog
        open={open}
        danger={vacuum}
        title={t('storage.cleanTitle')}
        body={t('storage.cleanBody')}
        confirmLabel={t('storage.cleanConfirm')}
        onConfirm={() => clean.mutate()}
        onClose={() => setOpen(false)}
        pending={clean.isPending}
        error={error}
      >
        <Checkbox
          checked={vacuum}
          onChange={(event) => setVacuum(event.target.checked)}
          label={
            <>
              <span className="block font-medium">{t('storage.vacuum')}</span>
              <span className="block text-13 text-fg-3">{t('storage.vacuumHelp')}</span>
            </>
          }
        />
      </ConfirmDialog>
    </>
  )
}

export function StoragePage() {
  const { t } = useI18n()
  useDocumentTitle(t('storage.title'))
  const isAdmin = useIsAdmin()
  const storage = useStorage()
  return (
    <>
      <PageHeader title={t('storage.title')} lead={t('storage.lead')} actions={isAdmin ? <CleanButton /> : undefined} />
      {storage.isPending ? (
        <LoadingRegion label={t('common.loading')} className="space-y-5">
          <Skeleton className="h-44 rounded-xl" />
          <Skeleton className="h-64 rounded-xl" />
        </LoadingRegion>
      ) : storage.isError ? (
        <Card>
          <ErrorState error={storage.error} onRetry={() => storage.refetch()} />
        </Card>
      ) : !storage.data ? (
        <Card>
          <EmptyState icon={HardDrive} title={t('reports.noData')} />
        </Card>
      ) : (
        <div className="space-y-5">
          <Tiles data={storage.data} />
          <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-2">
            <Panel id="by-host" title={t('storage.byHost')} icon={<Server className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
              <UsageTable rows={storage.data.hosts} kind="host" />
            </Panel>
            <Rules data={storage.data} isAdmin={isAdmin} />
          </div>
          <Panel id="top-jobs" title={t('storage.topJobs')} description={t('storage.topJobsLead')} icon={<ListChecks className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
            <UsageTable rows={storage.data.jobs} kind="job" />
          </Panel>
        </div>
      )}
    </>
  )
}
