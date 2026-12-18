import { useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Ban, CircleCheck, Clock, KeyRound, Plus, Server, SquareTerminal, Users, User } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSettings, useTokens } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useNow } from '../../lib/now'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { CreatedEnrollmentToken, EnrollmentToken } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Segmented, Select } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { CopyButton } from '../../components/ui/CopyButton'
import { useToast } from '../../components/ui/toast-context'
import { DEFAULT_EXPIRY, EXPIRY_CHOICES, MAX_USES, tokenState, type Expiry, type TokenState } from '../../lib/tokens'

function TokenStatus({ state }: { state: TokenState }) {
  const { t } = useI18n()
  if (state === 'active')
    return (
      <Badge tone="success" icon={CircleCheck}>
        {t('agents.active')}
      </Badge>
    )
  if (state === 'expired')
    return (
      <Badge tone="neutral" icon={Clock}>
        {t('agents.expired')}
      </Badge>
    )
  if (state === 'used')
    return (
      <Badge tone="neutral" icon={Users}>
        {t('agents.usedUp')}
      </Badge>
    )
  return (
    <Badge tone="neutral" icon={Ban}>
      {t('agents.revoked')}
    </Badge>
  )
}

type UsesMode = 'single' | 'several'

function CreateDialog({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (token: CreatedEnrollmentToken) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [expiry, setExpiry] = useState<Expiry>(DEFAULT_EXPIRY)
  const [usesMode, setUsesMode] = useState<UsesMode>('single')
  const [uses, setUses] = useState('5')
  const [errors, setErrors] = useState<{ name?: string; uses?: string }>({})

  const create = useMutation({
    mutationFn: () =>
      api.createEnrollmentToken({
        name: name.trim(),
        uses: usesMode === 'single' ? 1 : Number(uses),
        ...(expiry === 'never' ? {} : { expires_in_hours: Number(expiry) }),
      }),
    onSuccess: (token) => {
      void queryClient.invalidateQueries({ queryKey: keys.tokens })
      onCreated(token)
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const next: typeof errors = {}
    if (!name.trim()) next.name = t('channels.required')
    const count = Number(uses)
    if (usesMode === 'several' && (!Number.isInteger(count) || count < 2 || count > MAX_USES)) {
      next.uses = t('settings.range', { min: 2, max: MAX_USES })
    }
    setErrors(next)
    const first = next.name ? 'name' : next.uses ? 'uses' : null
    if (first) {
      event.currentTarget.querySelector<HTMLInputElement>(`[name=${first}]`)?.focus()
      return
    }
    create.mutate()
  }

  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('agents.create')}
      description={t('agents.createLead')}
      icon={<KeyRound className="size-5" aria-hidden="true" />}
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
        <Field label={t('agents.name')} error={errors.name}>
          <Input
            name="name"
            value={name}
            onChange={(event) => setName(event.target.value)}
            placeholder={t('agents.namePlaceholder')}
            autoComplete="off"
            required
          />
        </Field>
        <fieldset className="space-y-2">
          <legend className="text-13 font-medium text-fg">{t('agents.uses')}</legend>
          <Segmented<UsesMode>
            label={t('agents.uses')}
            value={usesMode}
            onChange={setUsesMode}
            className="flex w-full [&>button]:flex-1"
            options={[
              { value: 'single', label: t('agents.usesSingle'), icon: User },
              { value: 'several', label: t('agents.usesSeveral'), icon: Users },
            ]}
          />
          {usesMode === 'several' ? (
            <Field label={t('agents.usesCount')} error={errors.uses}>
              <Input
                name="uses"
                type="number"
                inputMode="numeric"
                min={2}
                max={MAX_USES}
                value={uses}
                onChange={(event) => setUses(event.target.value)}
                className="tabular w-28"
                autoComplete="off"
              />
            </Field>
          ) : (
            <p className="text-xs text-fg-3">{t('agents.usesSingleHelp')}</p>
          )}
        </fieldset>
        <Field label={t('agents.expires')} help={t('agents.expiresHelp')}>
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

function CommandBox({ text, testId, prompt = true }: { text: string; testId: string; prompt?: boolean }) {
  return (
    <div className="relative overflow-hidden rounded-lg border border-code-border bg-code">
      <pre
        className="scroll-code overflow-x-auto px-3.5 py-3 pr-12 font-mono text-[0.8125rem] leading-relaxed whitespace-pre-wrap break-all text-code-fg"
        translate="no"
        data-testid={testId}
      >
        {prompt ? <span className="select-none text-code-muted">$ </span> : null}
        {text}
      </pre>
      <div className="absolute top-2 right-2">
        <CopyButton text={text} iconOnly size="xs" variant="ghost" className="text-code-muted hover:bg-white/10 hover:text-code-fg" />
      </div>
    </div>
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
      icon={<CircleCheck className="size-5" aria-hidden="true" />}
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
            <h3 className="mb-1.5 text-13 font-medium text-fg">{t('agents.installCommand')}</h3>
            <CommandBox text={token.install_command} testId="install-command" />
            <p className="mt-2 text-13 text-fg-3">{t('agents.installHelp')}</p>
          </div>
          <div>
            <h3 className="mb-1.5 text-13 font-medium text-fg">{t('agents.token')}</h3>
            <CommandBox text={token.token} testId="enrollment-token" prompt={false} />
          </div>
          <Callout tone="warning">{t('agents.shownOnce')}</Callout>
        </div>
      ) : null}
    </Dialog>
  )
}

function TokenRows({ tokens, onRevoke }: { tokens: EnrollmentToken[]; onRevoke: (token: EnrollmentToken) => void }) {
  const { t, tn } = useI18n()
  const now = useNow()
  return (
    <ul className="divide-y divide-border">
      {tokens.map((token) => {
        const state = tokenState(token, now)
        const uses = token.uses ?? null
        return (
          <li
            key={token.id}
            className={cn(
              'grid gap-3 px-4 py-4 sm:px-5 md:grid-cols-[minmax(0,1.4fr)_minmax(0,0.8fr)_minmax(0,0.8fr)_minmax(0,0.7fr)_minmax(13rem,auto)] md:items-center md:gap-4',
              state !== 'active' && '[&_.token-name]:text-fg-2',
            )}
          >
            <div className="flex min-w-0 items-start gap-3">
              <span className={cn('mt-0.5 grid size-8 shrink-0 place-items-center rounded-lg', state === 'active' ? 'bg-accent-soft text-accent-text' : 'bg-surface-2 text-fg-3')}>
                <KeyRound className="size-4" aria-hidden="true" />
              </span>
              <div className="min-w-0">
                <p className="flex items-center gap-2">
                  <span className="token-name truncate font-medium text-fg">{token.name}</span>
                  <span className="md:hidden">
                    <TokenStatus state={state} />
                  </span>
                </p>
                <p className="mt-0.5 font-mono text-xs text-fg-3" translate="no">
                  {token.token_prefix}…
                </p>
              </div>
            </div>
            <dl className="grid grid-cols-3 gap-3 text-13 md:contents">
              <div className="min-w-0">
                <dt className="text-xs text-fg-3">{t('agents.created')}</dt>
                <dd className="mt-0.5 truncate text-fg-2">
                  <RelativeTime value={token.created_at} />
                </dd>
              </div>
              <div className="min-w-0">
                <dt className="text-xs text-fg-3">{t('agents.expires')}</dt>
                <dd className="mt-0.5 truncate text-fg-2">{token.expires_at ? <RelativeTime value={token.expires_at} /> : t('common.never')}</dd>
              </div>
              <div className="min-w-0">
                <dt className="text-xs text-fg-3">{t('agents.used')}</dt>
                <dd className="tabular mt-0.5 truncate text-fg-2">
                  {uses ? t('agents.usedOf', { used: token.used_count, uses }) : tn('agents.usedCount', token.used_count)}
                </dd>
              </div>
            </dl>
            <div className="flex items-center justify-end gap-3">
              <span className="hidden md:inline-flex">
                <TokenStatus state={state} />
              </span>
              {state === 'active' ? (
                <Button size="sm" variant="danger-ghost" onClick={() => onRevoke(token)} aria-label={t('agents.revokeAction', { name: token.name })}>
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

/** The three steps of adding a host, always in view. */
function HowTo() {
  const { t } = useI18n()
  const steps = [
    { icon: KeyRound, title: t('welcome.step1'), body: t('welcome.step1Body') },
    { icon: SquareTerminal, title: t('welcome.step2'), body: t('welcome.step2Body') },
    { icon: Server, title: t('welcome.step3'), body: t('welcome.step3Body') },
  ]
  return (
    <ol className="grid overflow-hidden rounded-xl border border-border bg-surface shadow-xs sm:grid-cols-3">
      {steps.map(({ icon: Icon, title, body }, index) => (
        <li key={title} className="flex gap-3 border-border p-4 not-first:border-t sm:p-5 sm:not-first:border-t-0 sm:not-first:border-l">
          <span className="tabular grid size-6 shrink-0 place-items-center rounded-full border border-border-strong bg-surface-2 text-xs font-semibold text-fg-2">
            {index + 1}
          </span>
          <div className="min-w-0">
            <p className="flex items-center gap-1.5 text-sm font-medium text-fg">
              <Icon className="size-4 text-fg-3" aria-hidden="true" />
              {title}
            </p>
            <p className="mt-1 text-13 text-fg-3">{body}</p>
          </div>
        </li>
      ))}
    </ol>
  )
}

export function AgentsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('agents.title'))
  const tokens = useTokens()
  const settings = useSettings()
  const queryClient = useQueryClient()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  // ?create=1 (from the empty states elsewhere) opens the form straight away.
  const [creating, setCreating] = useState(() => (params.get('create') ? Date.now() : 0))
  const [created, setCreated] = useState<CreatedEnrollmentToken | null>(null)
  const [revoking, setRevoking] = useState<EnrollmentToken | null>(null)

  const closeCreate = () => {
    setCreating(0)
    if (params.has('create')) {
      const next = new URLSearchParams(params)
      next.delete('create')
      setParams(next, { replace: true })
    }
  }

  const revoke = useMutation({
    mutationFn: (id: number) => api.revokeEnrollmentToken(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.tokens })
      setRevoking(null)
      toast.show(t('agents.revokedToast'), 'success')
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
      <PageHeader title={t('agents.title')} lead={t('agents.lead')} actions={createButton} />

      <div className="space-y-5">
        {settings.data && !settings.data.public_url ? (
          <Callout tone="warning">
            {t('agents.publicUrlMissing')}{' '}
            <Link to="/settings?tab=server" className="font-medium text-fg underline">
              {t('nav.settings')}
            </Link>
          </Callout>
        ) : null}

        <HowTo />

        <Panel id="tokens" title={t('agents.tokens')} icon={<KeyRound className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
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
        </Panel>
      </div>

      {creating ? (
        <CreateDialog
          key={creating}
          open
          onClose={closeCreate}
          onCreated={(token) => {
            closeCreate()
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

