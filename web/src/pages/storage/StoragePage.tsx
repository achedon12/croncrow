import { useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Archive, Brush, Eye, HardDrive, ListChecks, Pencil, Server, Trash2 } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useAllJobs, useStorage, useTags, useTeams } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useFormat } from '../../lib/useFormat'
import { useIsAdmin } from '../../lib/session'
import { isValidTag, normalizeTag } from '../../lib/filters'
import { RETENTION } from '../../lib/limits'
import { useI18n } from '../../i18n/useI18n'
import type { RetentionPreview, RetentionRule, RetentionRuleInput, Storage, StorageUsage } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card, Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, Input, Segmented, Select } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'
import { OutputSelect, PreviewBox, RuleSummary } from './RetentionParts'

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

/** The rule of the form, or the field errors. */
type Read = { body: RetentionRuleInput } | { errors: Record<string, string> }

function RuleForm({ editing, onDone }: { editing: RetentionRule | null; onDone: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const jobs = useAllJobs()
  const tags = useTags()
  const teams = useTeams()
  const form = useRef<HTMLFormElement>(null)
  const [scope, setScope] = useState<RetentionRule['scope']>(editing?.scope ?? 'tag')
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formKey, setFormKey] = useState(0)
  const [preview, setPreview] = useState<RetentionPreview | null>(null)
  const create = useMutation({
    mutationFn: (body: RetentionRuleInput) => api.createRetentionRule(body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.storage })
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      setFormKey((k) => k + 1)
      setPreview(null)
      toast.show(t('storage.ruleSaved'), 'success')
      onDone()
    },
  })
  const check = useMutation({ mutationFn: (body: RetentionRuleInput) => api.previewRetention(body), onSuccess: setPreview })
  const read = (): Read => {
    const data = new FormData(form.current!)
    const rawDays = String(data.get('days') ?? '').trim()
    const days = rawDays === '' ? 0 : Number(rawDays)
    const size = Number(data.get('max_output_bytes') ?? 0)
    const tag = normalizeTag(String(data.get('tag') ?? ''))
    const job = Number(data.get('job_id'))
    const team = Number(data.get('team_id'))
    const found: Record<string, string> = {}
    if (!editing) {
      if (scope === 'tag' && !isValidTag(tag)) found.tag = tag ? t('tags.invalid', { max: 32 }) : t('channels.required')
      if (scope === 'job' && !job) found.job_id = t('channels.required')
      if (scope === 'team' && !team) found.team_id = t('channels.required')
    }
    if (rawDays !== '' && (!Number.isInteger(days) || days < RETENTION.min || days > RETENTION.max)) found.days = t('settings.range', RETENTION)
    else if (days === 0 && !size) found.days = t('retention10.needOne')
    if (Object.keys(found).length) return { errors: found }
    const limits = { days, max_output_bytes: size }
    if (editing) {
      if (editing.scope === 'job') return { body: { scope: 'job', job_id: editing.job_id!, ...limits } }
      if (editing.scope === 'team') return { body: { scope: 'team', team_id: editing.team_id!, ...limits } }
      return { body: { scope: 'tag', tag: editing.tag, ...limits } }
    }
    if (scope === 'job') return { body: { scope, job_id: job, ...limits } }
    if (scope === 'team') return { body: { scope, team_id: team, ...limits } }
    return { body: { scope, tag, ...limits } }
  }
  const run = (then: (body: RetentionRuleInput) => void) => {
    const result = read()
    setErrors('errors' in result ? result.errors : {})
    if ('body' in result) then(result.body)
  }
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    run((body) => create.mutate(body))
  }
  const name = editing ? ruleName(editing) : ''
  return (
    <form
      ref={form}
      key={formKey}
      onSubmit={submit}
      onChange={() => setPreview(null)}
      className="space-y-3 border-t border-border px-4 py-4 sm:px-5"
      noValidate
      aria-label={editing ? t('retention10.editing', { name }) : t('storage.addRule')}
    >
      {editing ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-13 font-medium text-fg">{t('retention10.editing', { name })}</p>
          <Button size="sm" variant="ghost" onClick={onDone}>
            {t('common.cancel')}
          </Button>
        </div>
      ) : (
        <>
          <p className="text-13 font-medium text-fg">{t('storage.addRule')}</p>
          <Segmented
            label={t('storage.ruleScope')}
            value={scope}
            onChange={(value) => {
              setScope(value)
              setPreview(null)
            }}
            size="sm"
            options={[
              { value: 'tag', label: t('storage.scope.tag') },
              { value: 'job', label: t('storage.scope.job') },
              { value: 'team', label: t('teams.team') },
            ]}
          />
        </>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        {editing ? null : scope === 'tag' ? (
          <Field label={t('tags.tag')} error={errors.tag} className="sm:col-span-2">
            <Input name="tag" list="retention-tags" autoComplete="off" spellCheck={false} className="font-mono" />
          </Field>
        ) : scope === 'job' ? (
          <Field label={t('reports.job')} error={errors.job_id} className="sm:col-span-2">
            <Select name="job_id" defaultValue="">
              <option value="">{t('escalation.pick')}</option>
              {(jobs.data ?? []).map((job) => (
                <option key={job.id} value={job.id}>
                  {job.type === 'push' ? job.label : `${job.label} · ${job.hostname}`}
                </option>
              ))}
            </Select>
          </Field>
        ) : (
          <Field label={t('teams.team')} error={errors.team_id} className="sm:col-span-2">
            <Select name="team_id" defaultValue="">
              <option value="">{t('escalation.pick')}</option>
              {(teams.data ?? []).map((team) => (
                <option key={team.id} value={team.id}>
                  {team.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <Field label={t('settings.days')} error={errors.days}>
          <Input
            name="days"
            type="number"
            inputMode="numeric"
            min={RETENTION.min}
            max={RETENTION.max}
            defaultValue={editing ? editing.days || '' : 90}
            className="tabular"
            autoComplete="off"
          />
        </Field>
        <Field label={t('retention10.output')}>
          <OutputSelect name="max_output_bytes" defaultValue={editing?.max_output_bytes ?? 0} />
        </Field>
      </div>
      <datalist id="retention-tags">
        {(tags.data ?? []).map((tag) => (
          <option key={tag.tag} value={tag.tag} />
        ))}
      </datalist>
      <p className="text-xs text-fg-3">{t('storage.ruleHelp')}</p>
      <p className="text-xs text-fg-3">{t('retention10.outputHelp')}</p>
      {preview ? <PreviewBox preview={preview} teams /> : null}
      <div className="flex flex-wrap justify-end gap-2">
        <Button icon={<Eye className="size-4" aria-hidden="true" />} loading={check.isPending} onClick={() => run((body) => check.mutate(body))}>
          {t('retention10.preview')}
        </Button>
        <Button type="submit" variant="primary" loading={create.isPending}>
          {t('storage.saveRule')}
        </Button>
      </div>
      {check.isError ? <InlineError>{errorMessage(check.error, t)}</InlineError> : null}
      {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
    </form>
  )
}

/** What a rule is for: its tag, its team or its job. */
function ruleName(rule: RetentionRule) {
  if (rule.scope === 'tag') return rule.tag
  if (rule.scope === 'team') return rule.team?.name ?? `#${rule.team_id}`
  return rule.job?.label ?? `#${rule.job_id}`
}

function Rules({ data, isAdmin }: { data: Storage; isAdmin: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [deleting, setDeleting] = useState<RetentionRule | null>(null)
  const [editing, setEditing] = useState<RetentionRule | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteRetentionRule(id),
    onSuccess: (_, id) => {
      void queryClient.invalidateQueries({ queryKey: keys.storage })
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      setDeleting(null)
      if (editing?.id === id) setEditing(null)
      toast.show(t('storage.ruleDeleted'), 'success')
    },
  })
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
              {rule.scope === 'team' ? <span className="shrink-0 text-xs text-fg-3">{t('teams.team')}</span> : null}
              <div className="min-w-0 flex-1">
                {rule.scope === 'job' && rule.job ? (
                  <Link to={`/jobs/${rule.job.id}`} className="font-medium text-fg hover:underline" translate="no">
                    {rule.job.label}
                    <span className="ml-1.5 text-xs font-normal text-fg-3">{rule.job.hostname}</span>
                  </Link>
                ) : (
                  <span className={rule.scope === 'tag' ? 'font-mono text-13 font-medium text-fg' : 'text-13 font-medium text-fg'} translate="no">
                    {ruleName(rule)}
                  </span>
                )}
              </div>
              <RuleSummary days={rule.days} maxOutput={rule.max_output_bytes} />
              {isAdmin ? (
                <div className="flex shrink-0 items-center">
                  <IconButton label={t('retention10.edit', { name: ruleName(rule) })} size="sm" onClick={() => setEditing(rule)}>
                    <Pencil className="size-4" aria-hidden="true" />
                  </IconButton>
                  <IconButton
                    label={t('storage.deleteRule', { name: ruleName(rule) })}
                    size="sm"
                    onClick={() => {
                      remove.reset()
                      setDeleting(rule)
                    }}
                    className="hover:bg-danger-soft hover:text-danger"
                  >
                    <Trash2 className="size-4" aria-hidden="true" />
                  </IconButton>
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      {isAdmin ? <RuleForm key={editing?.id ?? 'new'} editing={editing} onDone={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('storage.deleteRuleTitle', { name: deleting ? ruleName(deleting) : '' })}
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
  const preview = useQuery({ queryKey: [...keys.storage, 'preview'], queryFn: () => api.previewRetention(), enabled: open, staleTime: 0, gcTime: 0 })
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
        {preview.data ? <PreviewBox preview={preview.data} teams /> : null}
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
