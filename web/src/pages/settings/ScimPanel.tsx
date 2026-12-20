import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleCheck, Network, Plus, ShieldCheck, Trash2, UsersRound } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useScim, useScimGroups, useScimTokens, useScimUsers, useTeams } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { ScimMapping, ScimStatus, ScimToken, TeamRole } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button, IconButton } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Select } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import { CodeBox } from '../../components/ui/CodeBox'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** Limits of the server (docs/scim.md). */
const NAME_MAX = 100
const GROUP_MAX = 256
const MAPPINGS_MAX = 100
const ROLES: TeamRole[] = ['viewer', 'editor', 'admin']

function CreateTokenDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (token: ScimToken) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [error, setError] = useState<string | null>(null)
  const create = useMutation({
    mutationFn: () => api.createScimToken(name.trim()),
    onSuccess: (token) => {
      void queryClient.invalidateQueries({ queryKey: keys.scim })
      onCreated(token)
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const value = name.trim()
    const found = !value ? t('channels.required') : value.length > NAME_MAX ? t('checks.nameTooLong', { max: NAME_MAX }) : null
    setError(found)
    if (!found) create.mutate()
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('scim.createToken')}
      description={t('scim.createTokenLead')}
      icon={<Network className="size-5" aria-hidden="true" />}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="scim-token-form" variant="primary" loading={create.isPending}>
            {t('scim.createToken')}
          </Button>
        </>
      }
    >
      <form id="scim-token-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('agents.name')} error={error}>
          <Input name="name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('scim.tokenNamePlaceholder')} autoComplete="off" required />
        </Field>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function TokensPanel({ status }: { status: ScimStatus }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const tokens = useScimTokens()
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState<ScimToken | null>(null)
  const [revoking, setRevoking] = useState<ScimToken | null>(null)
  const revoke = useMutation({
    mutationFn: (id: number) => api.deleteScimToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.scim })
      setRevoking(null)
      toast.show(t('scim.tokenRevoked'), 'success')
    },
  })
  return (
    <Panel
      id="scim"
      title={t('scim.title')}
      description={t('scim.lead')}
      icon={<Network className="size-4" aria-hidden="true" />}
      actions={
        status.enabled ? (
          <Button size="sm" variant="primary" onClick={() => setCreating(true)} icon={<Plus className="size-4" aria-hidden="true" />}>
            {t('scim.createToken')}
          </Button>
        ) : null
      }
    >
      <div className="space-y-4">
        {!status.enabled ? <Callout tone="warning">{t('scim.turnedOff')}</Callout> : null}
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={status.active ? 'success' : 'neutral'}>{status.active ? t('scim.on') : t('scim.off')}</Badge>
          {status.env_token ? <span className="text-13 text-fg-3">{t('scim.envToken')}</span> : null}
        </div>
        <div>
          <h3 className="mb-1.5 text-13 font-medium text-fg">{t('scim.baseUrl')}</h3>
          <CodeBox text={status.base_url} prompt={false} testId="scim-base-url" />
        </div>
        {tokens.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={1} />
          </LoadingRegion>
        ) : tokens.isError ? (
          <ErrorState error={tokens.error} onRetry={() => tokens.refetch()} />
        ) : tokens.data.length === 0 ? (
          <p className="text-13 text-fg-3">{t('scim.noToken')}</p>
        ) : (
          <ul className="divide-y divide-border rounded-lg border border-border">
            {tokens.data.map((token) => (
              <li key={token.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium text-fg">{token.name}</p>
                  <p className="mt-0.5 font-mono text-xs text-fg-3" translate="no">
                    {token.prefix}…
                  </p>
                </div>
                <p className="text-13 text-fg-3">
                  {t('apiTokens.lastUsed')} {token.last_used_at ? <RelativeTime value={token.last_used_at} /> : t('common.never')}
                </p>
                <Button size="sm" variant="danger-ghost" onClick={() => setRevoking(token)} aria-label={t('agents.revokeAction', { name: token.name })}>
                  {t('agents.revoke')}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </div>
      {creating ? (
        <CreateTokenDialog
          onClose={() => setCreating(false)}
          onCreated={(token) => {
            setCreating(false)
            setCreated(token)
          }}
        />
      ) : null}
      <Dialog
        open={created !== null}
        onClose={() => setCreated(null)}
        title={t('scim.createdTitle')}
        description={t('scim.createdLead')}
        icon={<CircleCheck className="size-5" aria-hidden="true" />}
        size="lg"
        footer={
          <Button variant="primary" onClick={() => setCreated(null)}>
            {t('agents.done')}
          </Button>
        }
      >
        {created?.token ? (
          <div className="space-y-5">
            <div>
              <h3 className="mb-1.5 text-13 font-medium text-fg">{t('scim.baseUrl')}</h3>
              <CodeBox text={status.base_url} prompt={false} />
            </div>
            <CodeBox text={created.token} prompt={false} testId="scim-token" label={t('agents.token')} />
            <Callout tone="warning">{t('apiTokens.shownOnce')}</Callout>
          </div>
        ) : null}
      </Dialog>
      <ConfirmDialog
        open={revoking !== null}
        title={t('agents.revokeTitle', { name: revoking?.name ?? '' })}
        body={t('scim.revokeBody')}
        confirmLabel={t('agents.revoke')}
        danger
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onClose={() => setRevoking(null)}
        pending={revoke.isPending}
        error={revoke.isError ? errorMessage(revoke.error, t) : null}
      />
    </Panel>
  )
}

type Row = ScimMapping & { key: number }

function MappingsPanel({ status }: { status: ScimStatus }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const teams = useTeams()
  const [rows, setRows] = useState<Row[]>(() => status.mappings.map((m, i) => ({ ...m, key: i })))
  const [adminGroup, setAdminGroup] = useState(status.admin_group)
  const [error, setError] = useState<string | null>(null)
  const save = useMutation({
    mutationFn: () =>
      api.setScimMappings(
        rows.map(({ group, team_id, role }) => ({ group: group.trim(), team_id, role })),
        status.admin_group_from_env ? undefined : adminGroup.trim(),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.scim })
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t('scim.mappingsSaved'), 'success')
    },
  })
  const firstTeam = teams.data?.[0]?.id ?? 1
  const update = (key: number, change: Partial<ScimMapping>) => setRows((list) => list.map((r) => (r.key === key ? { ...r, ...change } : r)))
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const seen = new Set<string>()
    let found: string | null = null
    for (const r of rows) {
      const group = r.group.trim()
      if (!group || group.length > GROUP_MAX) found = t('scim.groupRequired', { max: GROUP_MAX })
      else if (seen.has(`${group.toLowerCase()}\u0000${r.team_id}`)) found = t('scim.mappingTwice')
      seen.add(`${group.toLowerCase()}\u0000${r.team_id}`)
    }
    if (adminGroup.trim().length > GROUP_MAX) found = t('scim.groupRequired', { max: GROUP_MAX })
    setError(found)
    if (!found) save.mutate()
  }
  return (
    <Panel title={t('scim.mappings')} description={t('scim.mappingsLead')} icon={<UsersRound className="size-4" aria-hidden="true" />}>
      <form onSubmit={submit} className="space-y-4" noValidate>
        {rows.length === 0 ? <p className="text-13 text-fg-3">{t('scim.noMapping')}</p> : null}
        <ul className="space-y-3">
          {rows.map((row, i) => (
            <li key={row.key} className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_10rem_8rem_auto] sm:items-end">
              <Field label={t('scim.group')} className={i > 0 ? 'sm:[&>label]:sr-only' : undefined}>
                <Input value={row.group} maxLength={GROUP_MAX} onChange={(e) => update(row.key, { group: e.target.value })} placeholder={t('scim.groupPlaceholder')} />
              </Field>
              <Field label={t('teams.team')} className={i > 0 ? 'sm:[&>label]:sr-only' : undefined}>
                <Select value={String(row.team_id)} onChange={(e) => update(row.key, { team_id: Number(e.target.value) })}>
                  {(teams.data ?? []).map((team) => (
                    <option key={team.id} value={team.id}>
                      {team.name}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label={t('users.role')} className={i > 0 ? 'sm:[&>label]:sr-only' : undefined}>
                <Select value={row.role} onChange={(e) => update(row.key, { role: e.target.value as TeamRole })}>
                  {ROLES.map((role) => (
                    <option key={role} value={role}>
                      {t(`teams.role.${role}`)}
                    </option>
                  ))}
                </Select>
              </Field>
              <IconButton label={t('scim.removeMapping', { group: row.group || '…' })} onClick={() => setRows((list) => list.filter((r) => r.key !== row.key))}>
                <Trash2 className="size-4" aria-hidden="true" />
              </IconButton>
            </li>
          ))}
        </ul>
        <Button
          size="sm"
          disabled={rows.length >= MAPPINGS_MAX}
          onClick={() => setRows((list) => [...list, { key: Math.max(0, ...list.map((r) => r.key)) + 1, group: '', team_id: firstTeam, role: 'viewer' }])}
          icon={<Plus className="size-4" aria-hidden="true" />}
        >
          {t('scim.addMapping')}
        </Button>
        <Field label={t('scim.adminGroup')} help={status.admin_group_from_env ? t('scim.adminGroupFromEnv') : t('scim.adminGroupHelp')}>
          <Input value={adminGroup} maxLength={GROUP_MAX} disabled={status.admin_group_from_env} onChange={(e) => setAdminGroup(e.target.value)} placeholder={t('scim.adminGroupPlaceholder')} />
        </Field>
        {adminGroup.trim() ? <Callout tone="warning">{t('scim.adminGroupWarning')}</Callout> : null}
        {error ? <InlineError>{error}</InlineError> : null}
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={save.isPending}>
            {t('common.save')}
          </Button>
        </div>
      </form>
    </Panel>
  )
}

function ProvisionedPanel() {
  const { t, tn } = useI18n()
  const users = useScimUsers()
  const groups = useScimGroups()
  if (users.isPending || groups.isPending) {
    return (
      <LoadingRegion label={t('common.loading')}>
        <SkeletonRows rows={2} />
      </LoadingRegion>
    )
  }
  if (users.isError) return <ErrorState error={users.error} onRetry={() => users.refetch()} />
  if (groups.isError) return <ErrorState error={groups.error} onRetry={() => groups.refetch()} />
  return (
    <Panel title={t('scim.provisioned')} description={t('scim.provisionedLead')} icon={<UsersRound className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
      {users.data.length === 0 && groups.data.length === 0 ? (
        <EmptyState icon={UsersRound} title={t('scim.emptyTitle')} body={t('scim.emptyBody')} />
      ) : (
        <div className="divide-y divide-border">
          <section aria-labelledby="scim-users" className="px-4 py-3.5 sm:px-5">
            <h3 id="scim-users" className="text-13 font-medium text-fg">
              {tn('scim.accounts', users.data.length)}
            </h3>
            <ul className="mt-2 space-y-2">
              {users.data.map((u) => (
                <li key={u.id} className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="min-w-0 truncate font-medium text-fg" translate="no">
                    {u.email}
                  </span>
                  {u.user_name.toLowerCase() !== u.email.toLowerCase() ? (
                    <span className="truncate text-13 text-fg-3" translate="no">
                      {u.user_name}
                    </span>
                  ) : null}
                  <Badge tone={u.active ? 'success' : 'danger'}>{u.active ? t('scim.active') : t('scim.disabled')}</Badge>
                  {u.role === 'admin' ? (
                    <Badge tone="accent" icon={ShieldCheck}>
                      {t('users.role.admin')}
                    </Badge>
                  ) : null}
                  {u.groups.length ? (
                    <span className="w-full truncate text-13 text-fg-3 sm:w-auto" translate="no">
                      {u.groups.join(', ')}
                    </span>
                  ) : null}
                </li>
              ))}
            </ul>
          </section>
          <section aria-labelledby="scim-groups" className="px-4 py-3.5 sm:px-5">
            <h3 id="scim-groups" className="text-13 font-medium text-fg">
              {tn('scim.groups', groups.data.length)}
            </h3>
            <ul className="mt-2 space-y-2">
              {groups.data.map((g) => (
                <li key={g.id} className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="min-w-0 truncate font-medium text-fg" translate="no">
                    {g.display_name}
                  </span>
                  <span className="text-13 text-fg-3">{tn('scim.members', g.members)}</span>
                  {g.admin ? (
                    <Badge tone="accent" icon={ShieldCheck}>
                      {t('scim.adminGroupBadge')}
                    </Badge>
                  ) : null}
                  {g.teams.map((m) => (
                    <Badge key={m.team_id} tone="neutral">
                      <span translate="no">{m.team_name}</span>: {t(`teams.role.${m.role}`)}
                    </Badge>
                  ))}
                  {!g.admin && g.teams.length === 0 ? <span className="text-13 text-fg-3">{t('scim.unmapped')}</span> : null}
                </li>
              ))}
            </ul>
          </section>
        </div>
      )}
    </Panel>
  )
}

/** Settings → Provisioning: SCIM tokens, group mappings, what was provisioned. */
export function ScimPanel() {
  const { t } = useI18n()
  const status = useScim()
  if (status.isPending) {
    return (
      <LoadingRegion label={t('common.loading')}>
        <SkeletonRows rows={3} />
      </LoadingRegion>
    )
  }
  if (status.isError) return <ErrorState error={status.error} onRetry={() => status.refetch()} />
  return (
    <div className="space-y-5">
      <TokensPanel status={status.data} />
      <MappingsPanel key={JSON.stringify([status.data.mappings, status.data.admin_group])} status={status.data} />
      <ProvisionedPanel />
      <Callout>{t('scim.rules')}</Callout>
    </div>
  )
}
