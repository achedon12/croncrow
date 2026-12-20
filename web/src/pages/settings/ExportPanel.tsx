import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Send, Trash2, Waypoints } from 'lucide-react'
import { api } from '../../lib/api'
import { cn } from '../../lib/cn'
import { errorMessage } from '../../lib/errors'
import { keys, useExportDestinations, useTeams } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { ExportAuth, ExportDestination, ExportDestinationInput, ExportKind, ExportTransport, ExportType, RunStatus } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, Input, Segmented, Select, Switch, control } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import type { Tone } from '../../components/ui/status'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'
import { AuditStreamPanel } from './AuditStreamPanel'

/** Limits of the server (docs/export.md). */
const NAME_MAX = 100
const URL_MAX = 500
const SECRET_MAX = 1024
const CA_MAX = 64 << 10
const KINDS: ExportKind[] = ['run', 'incident', 'audit']
const STATUSES: RunStatus[] = ['success', 'failed', 'missed', 'unknown']
const TRANSPORTS: ExportTransport[] = ['tcp', 'tls', 'udp']
/** Syslog facilities (RFC 5424), by number. */
const FACILITIES = [
  'kern', 'user', 'mail', 'daemon', 'auth', 'syslog', 'lpr', 'news', 'uucp', 'cron', 'authpriv', 'ftp', 'ntp', 'audit', 'alert', 'clock',
  'local0', 'local1', 'local2', 'local3', 'local4', 'local5', 'local6', 'local7',
]

interface Draft {
  name: string
  type: ExportType
  enabled: boolean
  url: string
  tenant: string
  auth: ExportAuth
  username: string
  secret: string
  address: string
  transport: ExportTransport
  ca_pem: string
  server_name: string
  facility: number
  kinds: ExportKind[]
  statuses: RunStatus[]
  tags: string
  team_filter: boolean
  teams: number[]
  include_output: boolean
}

function draftOf(d: ExportDestination | null): Draft {
  return {
    name: d?.name ?? '',
    type: d?.type ?? 'loki',
    enabled: d?.enabled ?? true,
    url: d?.url ?? '',
    tenant: d?.tenant ?? '',
    auth: d?.auth ?? '',
    username: d?.username ?? '',
    secret: '',
    address: d?.address ?? '',
    transport: d?.transport || 'tcp',
    ca_pem: d?.ca_pem ?? '',
    server_name: d?.server_name ?? '',
    facility: d?.facility ?? 16,
    kinds: d?.kinds ?? [],
    statuses: d?.statuses ?? [],
    tags: (d?.tags ?? []).join(', '),
    team_filter: d?.team_filter ?? false,
    teams: d?.teams ?? [],
    include_output: d?.include_output ?? false,
  }
}

/** What a destination's form sends: the fields of its type, the secret only when typed. */
function inputOf(draft: Draft, creating: boolean): ExportDestinationInput {
  const common: ExportDestinationInput = {
    name: draft.name.trim(),
    enabled: draft.enabled,
    kinds: draft.kinds,
    statuses: draft.statuses,
    tags: draft.tags.split(',').map((t) => t.trim().toLowerCase()).filter(Boolean),
    team_filter: draft.team_filter,
    teams: draft.team_filter ? draft.teams : [],
    include_output: draft.include_output,
    ...(creating ? { type: draft.type } : {}),
  }
  if (draft.type === 'loki') {
    return {
      ...common,
      url: draft.url.trim(),
      tenant: draft.tenant.trim(),
      auth: draft.auth,
      username: draft.auth === 'basic' ? draft.username.trim() : '',
      ...(draft.auth && draft.secret ? { secret: draft.secret } : {}),
    }
  }
  return {
    ...common,
    address: draft.address.trim(),
    transport: draft.transport,
    facility: draft.facility,
    ca_pem: draft.transport === 'tls' ? draft.ca_pem : '',
    server_name: draft.transport === 'tls' ? draft.server_name.trim() : '',
  }
}

/** Where a destination sends, for the list. */
const targetOf = (d: ExportDestination) => (d.type === 'loki' ? d.url : `${d.transport}://${d.address}`)

function toggle<T>(list: T[], value: T, on: boolean): T[] {
  return on ? [...list.filter((v) => v !== value), value] : list.filter((v) => v !== value)
}

function DestinationDialog({ destination, onClose }: { destination: ExportDestination | null; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const teams = useTeams()
  const creating = destination === null
  const [draft, setDraft] = useState<Draft>(() => draftOf(destination))
  const [errors, setErrors] = useState<Record<string, string>>({})
  const set = (change: Partial<Draft>) => setDraft((d) => ({ ...d, ...change }))
  const save = useMutation({
    mutationFn: (input: ExportDestinationInput) =>
      creating ? api.createExportDestination(input) : api.updateExportDestination(destination.id, input),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: keys.exportDestinations })
      toast.show(t(creating ? 'export.created' : 'export.saved', { name: saved.name }), 'success')
      onClose()
    },
  })
  const urlChanged = !creating && draft.url.trim().replace(/\/+$/, '') !== destination.url
  const secretKept = !creating && destination.secret_set && !urlChanged && draft.auth === destination.auth

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const found: Record<string, string> = {}
    const name = draft.name.trim()
    if (!name) found.name = t('channels.required')
    else if (name.length > NAME_MAX) found.name = t('checks.nameTooLong', { max: NAME_MAX })
    if (draft.type === 'loki') {
      if (!draft.url.trim()) found.url = t('channels.required')
      else if (!/^https?:\/\/\S+$/i.test(draft.url.trim()) || draft.url.length > URL_MAX) found.url = t('export.urlInvalid')
      if (draft.auth === 'basic' && !draft.username.trim()) found.username = t('channels.required')
      if (draft.auth && !draft.secret && !secretKept) found.secret = t('export.secretNeeded')
    } else {
      if (!/^(\[[^\]]+\]|[^\s:[\]]+):\d{1,5}$/.test(draft.address.trim())) found.address = t('export.addressInvalid')
      if (draft.ca_pem.length > CA_MAX) found.ca_pem = t('export.caTooLarge')
    }
    if (draft.team_filter && draft.teams.length === 0) found.teams = t('export.teamsNeeded')
    setErrors(found)
    if (Object.keys(found).length === 0) save.mutate(inputOf(draft, creating))
  }

  return (
    <Dialog
      open
      onClose={onClose}
      title={creating ? t('export.add') : t('export.editTitle', { name: destination.name })}
      description={t('export.dialogLead')}
      icon={<Waypoints className="size-5" aria-hidden="true" />}
      size="lg"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="export-form" variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </>
      }
    >
      <form id="export-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('agents.name')} error={errors.name}>
          <Input value={draft.name} maxLength={NAME_MAX} onChange={(e) => set({ name: e.target.value })} placeholder={t('export.namePlaceholder')} autoComplete="off" />
        </Field>
        {creating ? (
          <Segmented
            label={t('export.type')}
            value={draft.type}
            onChange={(type) => set({ type })}
            options={[
              { value: 'loki', label: 'Grafana Loki' },
              { value: 'syslog', label: 'Syslog' },
            ]}
          />
        ) : null}
        {draft.type === 'loki' ? (
          <>
            <Field label={t('export.url')} help={t('export.urlHelp')} error={errors.url}>
              <Input value={draft.url} maxLength={URL_MAX} onChange={(e) => set({ url: e.target.value })} placeholder="https://logs-prod-012.grafana.net" spellCheck={false} autoCapitalize="none" inputMode="url" />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t('export.tenant')} optional={t('common.optional')} help={t('export.tenantHelp')}>
                <Input value={draft.tenant} maxLength={150} onChange={(e) => set({ tenant: e.target.value })} spellCheck={false} autoCapitalize="none" />
              </Field>
              <Field label={t('export.auth')}>
                <Select value={draft.auth} onChange={(e) => set({ auth: e.target.value as ExportAuth })}>
                  <option value="">{t('export.authNone')}</option>
                  <option value="basic">{t('export.authBasic')}</option>
                  <option value="bearer">{t('export.authBearer')}</option>
                </Select>
              </Field>
            </div>
            {draft.auth ? (
              <div className="grid gap-4 sm:grid-cols-2">
                {draft.auth === 'basic' ? (
                  <Field label={t('export.username')} error={errors.username}>
                    <Input value={draft.username} maxLength={200} onChange={(e) => set({ username: e.target.value })} autoComplete="off" spellCheck={false} autoCapitalize="none" />
                  </Field>
                ) : null}
                <Field
                  label={draft.auth === 'basic' ? t('export.password') : t('export.token')}
                  help={secretKept ? t('export.secretKept') : urlChanged && destination?.secret_set ? t('export.secretAgain') : undefined}
                  error={errors.secret}
                >
                  <Input type="password" value={draft.secret} maxLength={SECRET_MAX} onChange={(e) => set({ secret: e.target.value })} autoComplete="new-password" placeholder={secretKept ? '••••••••' : undefined} />
                </Field>
              </div>
            ) : null}
          </>
        ) : (
          <>
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_8rem_10rem]">
              <Field label={t('export.address')} help={t('export.addressHelp')} error={errors.address}>
                <Input value={draft.address} maxLength={300} onChange={(e) => set({ address: e.target.value })} placeholder="syslog.example.com:6514" spellCheck={false} autoCapitalize="none" />
              </Field>
              <Field label={t('export.transport')}>
                <Select value={draft.transport} onChange={(e) => set({ transport: e.target.value as ExportTransport })}>
                  {TRANSPORTS.map((v) => (
                    <option key={v} value={v}>
                      {t(`export.transport.${v}`)}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label={t('export.facility')}>
                <Select value={String(draft.facility)} onChange={(e) => set({ facility: Number(e.target.value) })}>
                  {FACILITIES.map((f, i) => (
                    <option key={f} value={i}>
                      {i} · {f}
                    </option>
                  ))}
                </Select>
              </Field>
            </div>
            {draft.transport === 'tls' ? (
              <>
                <Field label={t('export.serverName')} optional={t('common.optional')} help={t('export.serverNameHelp')}>
                  <Input value={draft.server_name} maxLength={253} onChange={(e) => set({ server_name: e.target.value })} spellCheck={false} autoCapitalize="none" />
                </Field>
                <Field label={t('export.ca')} optional={t('common.optional')} help={t('export.caHelp')} error={errors.ca_pem}>
                  <textarea
                    rows={4}
                    value={draft.ca_pem}
                    onChange={(e) => set({ ca_pem: e.target.value })}
                    className={cn(control, 'min-h-20 py-2 font-mono text-xs')}
                    placeholder="-----BEGIN CERTIFICATE-----"
                    spellCheck={false}
                  />
                </Field>
              </>
            ) : null}
            {draft.transport === 'udp' ? <Callout>{t('export.udpNote')}</Callout> : null}
          </>
        )}
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium text-fg">{t('export.kinds')}</legend>
          <p className="text-13 text-fg-3">{t('export.kindsHelp')}</p>
          <div className="grid gap-2 sm:grid-cols-3">
            {KINDS.map((k) => (
              <Checkbox key={k} label={t(`export.kind.${k}`)} checked={draft.kinds.includes(k)} onChange={(e) => set({ kinds: toggle(draft.kinds, k, e.target.checked) })} />
            ))}
          </div>
        </fieldset>
        <fieldset className="space-y-2">
          <legend className="text-sm font-medium text-fg">{t('export.statuses')}</legend>
          <p className="text-13 text-fg-3">{t('export.statusesHelp')}</p>
          <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
            {STATUSES.map((s) => (
              <Checkbox key={s} label={t(`run.${s}`)} checked={draft.statuses.includes(s)} onChange={(e) => set({ statuses: toggle(draft.statuses, s, e.target.checked) })} />
            ))}
          </div>
        </fieldset>
        <Field label={t('export.tags')} optional={t('common.optional')} help={t('export.tagsHelp')}>
          <Input value={draft.tags} onChange={(e) => set({ tags: e.target.value })} placeholder="prod, backups" spellCheck={false} autoCapitalize="none" />
        </Field>
        <Switch checked={draft.team_filter} onChange={(on) => set({ team_filter: on })} label={t('export.teamFilter')} description={t('export.teamFilterHelp')} />
        {draft.team_filter ? (
          <div className="space-y-1.5">
            <div className="grid gap-2 sm:grid-cols-2">
              {(teams.data ?? []).map((team) => (
                <Checkbox
                  key={team.id}
                  label={<span translate="no">{team.name}</span>}
                  checked={draft.teams.includes(team.id)}
                  onChange={(e) => set({ teams: toggle(draft.teams, team.id, e.target.checked) })}
                />
              ))}
            </div>
            {errors.teams ? <InlineError>{errors.teams}</InlineError> : null}
          </div>
        ) : null}
        <Switch checked={draft.include_output} onChange={(on) => set({ include_output: on })} label={t('export.includeOutput')} description={t('export.includeOutputHelp')} />
        <Switch checked={draft.enabled} onChange={(on) => set({ enabled: on })} label={t('export.enabled')} description={t('export.enabledHelp')} />
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

const STATUS_TONE: Record<ExportDestination['status'], Tone> = { new: 'neutral', ok: 'success', error: 'danger' }

function DestinationRow({ d, onEdit, onDelete }: { d: ExportDestination; onEdit: () => void; onDelete: () => void }) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const test = useMutation({
    mutationFn: () => api.testExportDestination(d.id),
    onSuccess: (res) => {
      if (res.ok) toast.show(t('export.testSent', { name: d.name }), 'success')
      else toast.show(t('channels.testFailed', { message: res.error ?? '' }), 'error')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  return (
    <li className="space-y-2 px-4 py-3.5 sm:px-5">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <div className="min-w-0 flex-1">
          <p className="flex flex-wrap items-center gap-2">
            <span className="truncate font-medium text-fg">{d.name}</span>
            <Badge tone="neutral">{d.type === 'loki' ? 'Loki' : 'Syslog'}</Badge>
            {d.enabled ? <Badge tone={STATUS_TONE[d.status]}>{t(`export.status.${d.status}`)}</Badge> : <Badge tone="neutral">{t('export.off')}</Badge>}
          </p>
          <p className="mt-0.5 truncate font-mono text-xs text-fg-3" translate="no">
            {targetOf(d)}
          </p>
        </div>
        <div className="flex items-center gap-1">
          <Button size="sm" onClick={() => test.mutate()} loading={test.isPending} icon={<Send className="size-4" aria-hidden="true" />} aria-label={t('export.testAction', { name: d.name })}>
            {t('export.test')}
          </Button>
          <IconButton label={t('export.editAction', { name: d.name })} onClick={onEdit}>
            <Pencil className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton label={t('export.deleteAction', { name: d.name })} onClick={onDelete}>
            <Trash2 className="size-4" aria-hidden="true" />
          </IconButton>
        </div>
      </div>
      <dl className="flex flex-wrap gap-x-5 gap-y-1 text-13 text-fg-3">
        <div className="flex gap-1">
          <dt>{t('export.queued')}</dt>
          <dd className="font-medium text-fg tabular-nums">{d.queued}</dd>
        </div>
        <div className="flex gap-1">
          <dt>{t('export.sent')}</dt>
          <dd className="font-medium text-fg tabular-nums">{d.sent}</dd>
        </div>
        <div className="flex gap-1">
          <dt>{t('export.dropped')}</dt>
          <dd className={cn('font-medium tabular-nums', d.dropped > 0 ? 'text-danger' : 'text-fg')}>{d.dropped}</dd>
        </div>
        <div className="flex gap-1">
          <dt>{t('export.lastSuccess')}</dt>
          <dd className="text-fg">{d.last_success_at ? <RelativeTime value={d.last_success_at} /> : t('common.never')}</dd>
        </div>
      </dl>
      {d.status === 'error' && d.last_error ? (
        <p className="text-13 text-danger">
          {t('export.lastError')} {d.last_error_at ? <RelativeTime value={d.last_error_at} /> : null}: <span className="break-words">{d.last_error}</span>
        </p>
      ) : null}
      <p className="text-xs text-fg-3">
        {d.kinds.length ? d.kinds.map((k) => t(`export.kind.${k}`)).join(', ') : t('export.allKinds')}
        {d.team_filter ? ` · ${tn('export.teamsCount', d.teams.length)}` : ''}
        {d.include_output ? ` · ${t('export.withOutput')}` : ''}
      </p>
    </li>
  )
}

/** Settings → Export: where runs, incidents and the audit log are sent (admins). */
export function ExportPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const list = useExportDestinations()
  const [editing, setEditing] = useState<ExportDestination | 'new' | null>(null)
  const [deleting, setDeleting] = useState<ExportDestination | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteExportDestination(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.exportDestinations })
      setDeleting(null)
      toast.show(t('export.deleted'), 'success')
    },
  })
  return (
    <div className="space-y-5">
      <Panel
        id="export"
        title={t('export.title')}
        description={t('export.lead')}
        icon={<Waypoints className="size-4" aria-hidden="true" />}
        bodyClassName="p-0 sm:p-0"
        actions={
          <Button size="sm" variant="primary" onClick={() => setEditing('new')} icon={<Plus className="size-4" aria-hidden="true" />}>
            {t('export.add')}
          </Button>
        }
      >
        {list.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : list.isError ? (
          <ErrorState error={list.error} onRetry={() => list.refetch()} />
        ) : list.data.length === 0 ? (
          <EmptyState icon={Waypoints} title={t('export.emptyTitle')} body={t('export.emptyBody')} />
        ) : (
          <ul className="divide-y divide-border">
            {list.data.map((d) => (
              <DestinationRow key={d.id} d={d} onEdit={() => setEditing(d)} onDelete={() => setDeleting(d)} />
            ))}
          </ul>
        )}
      </Panel>
      <Callout>{t('export.rules')}</Callout>
      <AuditStreamPanel />
      {editing ? <DestinationDialog destination={editing === 'new' ? null : editing} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('export.deleteTitle', { name: deleting?.name ?? '' })}
        body={t('export.deleteBody')}
        confirmLabel={t('common.delete')}
        danger
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </div>
  )
}
