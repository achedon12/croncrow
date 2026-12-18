import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Ban, CircleCheck, Clock, KeyRound, Plus, TriangleAlert } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSettings, useTokens } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useNow } from '../../lib/now'
import { useI18n } from '../../i18n/useI18n'
import type { CreatedEnrollmentToken, EnrollmentToken } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Select } from '../../components/ui/Form'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { CopyButton } from '../../components/ui/CopyButton'
import { useToast } from '../../components/ui/toast-context'
import { EXPIRY_CHOICES, tokenState, type Expiry, type TokenState } from '../../lib/tokens'

function TokenStatus({ state }: { state: TokenState }) {
  const { t } = useI18n()
  if (state === 'active')
    return (
      <Badge tone="ok" icon={CircleCheck}>
        {t('agents.active')}
      </Badge>
    )
  if (state === 'expired')
    return (
      <Badge tone="neutral" icon={Clock}>
        {t('agents.expired')}
      </Badge>
    )
  return (
    <Badge tone="neutral" icon={Ban}>
      {t('agents.revoked')}
    </Badge>
  )
}

function CreateDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (token: CreatedEnrollmentToken) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [expiry, setExpiry] = useState<Expiry>('24')
  const [nameError, setNameError] = useState<string | null>(null)

  const create = useMutation({
    mutationFn: () =>
      api.createEnrollmentToken({
        name: name.trim(),
        ...(expiry === 'never' ? {} : { expires_in_hours: Number(expiry) }),
      }),
    onSuccess: (token) => {
      void queryClient.invalidateQueries({ queryKey: keys.tokens })
      onCreated(token)
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!name.trim()) {
      setNameError(t('channels.required'))
      event.currentTarget.querySelector<HTMLInputElement>('[name=name]')?.focus()
      return
    }
    setNameError(null)
    create.mutate()
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('agents.create')}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="token-form" variant="primary" loading={create.isPending}>
            {t('agents.create')}
          </Button>
        </>
      }
    >
      <form id="token-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('agents.name')} error={nameError}>
          <Input
            name="name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder={t('agents.namePlaceholder')}
            autoComplete="off"
            required
          />
        </Field>
        <Field label={t('agents.expires')}>
          <Select name="expires" value={expiry} onChange={(event) => setExpiry(event.target.value as Expiry)}>
            {EXPIRY_CHOICES.map((value) => (
              <option key={value} value={value}>
                {t(`agents.expiresIn.${value}`)}
              </option>
            ))}
          </Select>
        </Field>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function CreatedDialog({ token, onClose }: { token: CreatedEnrollmentToken | null; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Dialog
      open={token !== null}
      onClose={onClose}
      title={t('agents.createdTitle')}
      description={t('agents.createdLead')}
      size="lg"
      footer={
        <Button variant="primary" onClick={onClose}>
          {t('agents.done')}
        </Button>
      }
    >
      {token ? (
        <div className="space-y-5">
          <div>
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-sm font-medium text-fg">{t('agents.token')}</h3>
              <CopyButton text={token.token} variant="ghost" />
            </div>
            <code
              className="mt-1.5 block break-all rounded-lg border border-line bg-subtle px-3 py-2.5 font-mono text-[0.8125rem] text-fg"
              translate="no"
              data-testid="enrollment-token"
            >
              {token.token}
            </code>
          </div>
          <div>
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-sm font-medium text-fg">{t('agents.installCommand')}</h3>
              <CopyButton text={token.install_command} variant="ghost" />
            </div>
            <pre
              className="mt-1.5 overflow-x-auto whitespace-pre-wrap break-all rounded-lg bg-[#111216] px-3.5 py-3 font-mono text-[0.8125rem] leading-relaxed text-[#f6f4ef]"
              translate="no"
              data-testid="install-command"
            >
              <span className="select-none text-[#a9abb0]">$ </span>
              {token.install_command}
            </pre>
            <p className="mt-2 text-[0.8125rem] text-muted">{t('agents.installHelp')}</p>
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}

function TokenRows({ tokens, onRevoke }: { tokens: EnrollmentToken[]; onRevoke: (token: EnrollmentToken) => void }) {
  const { t, tn } = useI18n()
  const now = useNow()
  return (
    <ul className="divide-y divide-line">
      {tokens.map((token) => {
        const state = tokenState(token, now)
        return (
          <li key={token.id} className="grid gap-3 px-4 py-4 sm:px-5 md:grid-cols-[minmax(0,1.3fr)_minmax(0,0.8fr)_minmax(0,0.8fr)_minmax(15rem,auto)] md:items-center md:gap-4">
            <div className="min-w-0">
              <p className="flex items-center gap-2">
                <span className="truncate font-medium text-fg">{token.name}</span>
                <span className="md:hidden">
                  <TokenStatus state={state} />
                </span>
              </p>
              <p className="mt-0.5 font-mono text-[0.8125rem] text-muted" translate="no">
                {token.token_prefix}…
              </p>
              {token.last_used_at ? (
                <p className="mt-0.5 text-xs text-muted">
                  {t('agents.lastUsed')} <RelativeTime value={token.last_used_at} />
                </p>
              ) : null}
            </div>
            <dl className="grid grid-cols-2 gap-3 text-sm md:contents">
              <div className="min-w-0">
                <dt className="text-xs text-muted">{t('agents.created')}</dt>
                <dd className="text-fg">
                  <RelativeTime value={token.created_at} />
                </dd>
              </div>
              <div className="min-w-0">
                <dt className="text-xs text-muted">{t('agents.expires')}</dt>
                <dd className="text-fg">{token.expires_at ? <RelativeTime value={token.expires_at} /> : t('common.never')}</dd>
              </div>
              <div className="col-span-2 min-w-0 md:hidden">
                <dt className="sr-only">{t('agents.used')}</dt>
                <dd className="text-muted">{tn('agents.usedCount', token.used_count)}</dd>
              </div>
            </dl>
            <div className="flex items-center justify-between gap-3 md:justify-end">
              <span className="hidden text-sm text-muted tabular-nums md:inline">{tn('agents.usedCount', token.used_count)}</span>
              <span className="hidden md:inline-flex">
                <TokenStatus state={state} />
              </span>
              {state === 'active' ? (
                <Button size="sm" onClick={() => onRevoke(token)} aria-label={t('agents.revokeAction', { name: token.name })}>
                  {t('agents.revoke')}
                </Button>
              ) : (
                <span className="hidden w-[4.75rem] md:block" aria-hidden="true" />
              )}
            </div>
          </li>
        )
      })}
    </ul>
  )
}

export function AgentsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('agents.title'))
  const tokens = useTokens()
  const settings = useSettings()
  const queryClient = useQueryClient()
  const toast = useToast()
  const [creating, setCreating] = useState(0)
  const [created, setCreated] = useState<CreatedEnrollmentToken | null>(null)
  const [revoking, setRevoking] = useState<EnrollmentToken | null>(null)

  const revoke = useMutation({
    mutationFn: (id: number) => api.revokeEnrollmentToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.tokens })
      setRevoking(null)
      toast.show(t('agents.revokedToast'))
    },
  })

  const createButton = (
    <Button variant="primary" onClick={() => setCreating(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
      {t('agents.create')}
    </Button>
  )

  const sorted = tokens.data ? [...tokens.data].sort((a, b) => b.created_at.localeCompare(a.created_at)) : []

  return (
    <>
      <PageHeader title={t('agents.title')} lead={t('agents.lead')} actions={sorted.length ? createButton : null} />

      {settings.data && !settings.data.public_url ? (
        <p className="mb-4 flex items-start gap-2.5 rounded-xl border border-line bg-warn-soft px-4 py-3 text-sm text-fg">
          <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warn" aria-hidden="true" />
          <span>
            {t('agents.publicUrlMissing')}{' '}
            <Link to="/settings" className="font-medium text-link underline">
              {t('nav.settings')}
            </Link>
          </span>
        </p>
      ) : null}

      <Card className="overflow-hidden">
        {tokens.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        ) : tokens.isError ? (
          <ErrorState error={tokens.error} onRetry={() => tokens.refetch()} />
        ) : sorted.length === 0 ? (
          <EmptyState icon={KeyRound} title={t('agents.emptyTitle')} body={t('agents.emptyBody')} action={createButton} />
        ) : (
          <TokenRows
            tokens={sorted}
            onRevoke={(token) => {
              revoke.reset()
              setRevoking(token)
            }}
          />
        )}
      </Card>

      {creating ? (
        <CreateDialog
          key={creating}
          open
          onClose={() => setCreating(0)}
          onCreated={(token) => {
            setCreating(0)
            setCreated(token)
          }}
        />
      ) : null}
      <CreatedDialog token={created} onClose={() => setCreated(null)} />
      <ConfirmDialog
        open={revoking !== null}
        title={t('agents.revokeTitle', { name: revoking?.name ?? '' })}
        body={t('agents.revokeBody')}
        confirmLabel={t('agents.revoke')}
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onClose={() => setRevoking(null)}
        pending={revoke.isPending}
        error={revoke.isError ? errorMessage(revoke.error, t) : null}
      />
    </>
  )
}
