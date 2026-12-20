import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleCheck, KeyRound, Plus } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useApiTokens } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { ApiToken, ApiTokenScope } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, Input } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import { CodeBox } from '../../components/ui/CodeBox'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

const NAME_MAX = 100
/** The opt-in scopes, on top of read (docs/security.md). */
const EXTRA_SCOPES = ['runs:output', 'incidents:ack', 'config:write', 'checks:import', 'deploys:write'] as const satisfies readonly ApiTokenScope[]
const SCOPE_LABEL = {
  read: 'apiTokens.scopeRead',
  'runs:output': 'apiTokens.scopeRunOutput',
  'incidents:ack': 'apiTokens.scopeAck',
  'config:write': 'apiTokens.scopeConfig',
  'checks:import': 'apiTokens.scopeChecksImport',
  'deploys:write': 'apiTokens.scopeDeploysWrite',
} as const
const SCOPE_HELP = {
  'runs:output': 'apiTokens.scopeRunOutputHelp',
  'incidents:ack': 'apiTokens.scopeAckHelp',
  'config:write': 'apiTokens.scopeConfigHelp',
  'checks:import': 'apiTokens.scopeChecksImportHelp',
  'deploys:write': 'apiTokens.scopeDeploysWriteHelp',
} as const

function CreateTokenDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (token: ApiToken) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [scopes, setScopes] = useState<ApiTokenScope[]>([])
  const [error, setError] = useState<string | null>(null)
  const create = useMutation({
    mutationFn: () => api.createApiToken(name.trim(), scopes),
    onSuccess: (token) => {
      void queryClient.invalidateQueries({ queryKey: keys.apiTokens })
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
      open={open}
      onClose={onClose}
      title={t('apiTokens.create')}
      description={t('apiTokens.createLead')}
      icon={<KeyRound className="size-5" aria-hidden="true" />}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="api-token-form" variant="primary" loading={create.isPending}>
            {t('apiTokens.create')}
          </Button>
        </>
      }
    >
      <form id="api-token-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('agents.name')} error={error}>
          <Input name="name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('apiTokens.namePlaceholder')} autoComplete="off" required />
        </Field>
        <fieldset>
          <legend className="text-13 font-medium text-fg">{t('apiTokens.scopes')}</legend>
          <p className="mt-0.5 text-xs text-fg-3">{t('apiTokens.scopesLead')}</p>
          <div className="mt-2 space-y-2">
            {EXTRA_SCOPES.map((scope) => (
              <div key={scope}>
                <Checkbox
                  name={`scope-${scope}`}
                  label={t(SCOPE_LABEL[scope])}
                  checked={scopes.includes(scope)}
                  onChange={(event) => setScopes((list) => (event.target.checked ? [...list, scope] : list.filter((s) => s !== scope)))}
                />
                <p className="mt-1 px-1 text-xs text-fg-3">{t(SCOPE_HELP[scope])}</p>
              </div>
            ))}
          </div>
        </fieldset>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

export function ApiTokensPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const tokens = useApiTokens()
  const [creating, setCreating] = useState(0)
  const [created, setCreated] = useState<ApiToken | null>(null)
  const [revoking, setRevoking] = useState<ApiToken | null>(null)
  const revoke = useMutation({
    mutationFn: (id: number) => api.deleteApiToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.apiTokens })
      setRevoking(null)
      toast.show(t('apiTokens.revoked'), 'success')
    },
  })
  const button = (
    <Button size="sm" variant="primary" onClick={() => setCreating(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('apiTokens.create')}
    </Button>
  )
  const example = `curl -H "Authorization: Bearer ${created?.token ?? 'ccro_…'}" ${window.location.origin}/api/jobs?status=failing`
  return (
    <div className="space-y-5">
      <Panel
        id="api-tokens"
        title={t('apiTokens.title')}
        description={t('apiTokens.lead')}
        icon={<KeyRound className="size-4" aria-hidden="true" />}
        actions={button}
        bodyClassName="p-0 sm:p-0"
      >
        {tokens.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : tokens.isError ? (
          <ErrorState error={tokens.error} onRetry={() => tokens.refetch()} />
        ) : tokens.data.length === 0 ? (
          <EmptyState icon={KeyRound} title={t('apiTokens.emptyTitle')} body={t('apiTokens.emptyBody')} />
        ) : (
          <ul className="divide-y divide-border">
            {tokens.data.map((token) => (
              <li key={token.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3.5 sm:px-5">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium text-fg">{token.name}</p>
                  <p className="mt-0.5 font-mono text-xs text-fg-3" translate="no">
                    {token.prefix}…
                  </p>
                  <div className="mt-1.5 flex flex-wrap gap-1" aria-label={t('apiTokens.scopes')}>
                    {(token.scopes?.length ? token.scopes : (['read'] as ApiTokenScope[])).map((scope) => (
                      <Badge key={scope} tone={scope === 'read' ? 'neutral' : 'warning'}>
                        {t(SCOPE_LABEL[scope] ?? 'apiTokens.scopeRead')}
                      </Badge>
                    ))}
                  </div>
                  {token.owner ? <p className="mt-1 text-xs text-fg-3">{t('apiTokens.owner', { email: token.owner })}</p> : null}
                </div>
                <dl className="grid grid-cols-2 gap-x-6 text-13">
                  <div>
                    <dt className="text-xs text-fg-3">{t('agents.created')}</dt>
                    <dd className="mt-0.5 text-fg-2">
                      <RelativeTime value={token.created_at} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-fg-3">{t('apiTokens.lastUsed')}</dt>
                    <dd className="mt-0.5 text-fg-2">{token.last_used_at ? <RelativeTime value={token.last_used_at} /> : t('common.never')}</dd>
                  </div>
                </dl>
                <Button size="sm" variant="danger-ghost" onClick={() => setRevoking(token)} aria-label={t('agents.revokeAction', { name: token.name })}>
                  {t('agents.revoke')}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </Panel>
      <Callout>{t('apiTokens.scope')}</Callout>

      {creating ? (
        <CreateTokenDialog
          key={creating}
          open
          onClose={() => setCreating(0)}
          onCreated={(token) => {
            setCreating(0)
            setCreated(token)
          }}
        />
      ) : null}
      <Dialog
        open={created !== null}
        onClose={() => setCreated(null)}
        title={t('apiTokens.createdTitle')}
        description={t('agents.createdLead')}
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
            <CodeBox text={created.token} prompt={false} testId="api-token" label={t('agents.token')} />
            <div>
              <h3 className="mb-1.5 text-13 font-medium text-fg">{t('apiTokens.example')}</h3>
              <CodeBox text={example} />
            </div>
            <Callout tone="warning">{t('apiTokens.shownOnce')}</Callout>
          </div>
        ) : null}
      </Dialog>
      <ConfirmDialog
        open={revoking !== null}
        title={t('agents.revokeTitle', { name: revoking?.name ?? '' })}
        body={t('apiTokens.revokeBody')}
        confirmLabel={t('agents.revoke')}
        danger
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onClose={() => setRevoking(null)}
        pending={revoke.isPending}
        error={revoke.isError ? errorMessage(revoke.error, t) : null}
      />
    </div>
  )
}
