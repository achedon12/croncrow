import { useState, type FormEvent, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Fingerprint, KeyRound, ShieldCheck, Smartphone, Trash2 } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { fetchSession } from '../../lib/session'
import { createPasskey, passkeyCancelled, passkeysSupported } from '../../lib/passkeys'
import type { Settings, TotpSetup } from '../../lib/types'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button, IconButton } from '../../components/ui/Button'
import { CopyButton } from '../../components/ui/CopyButton'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Input, Switch } from '../../components/ui/Form'
import { Callout, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** A QR code drawn from its rows of 0 and 1, black on white whatever the theme: scanners need the contrast. */
export function QrCode({ rows, label }: { rows: string[]; label: string }) {
  const size = rows.length + 8
  let path = ''
  rows.forEach((row, y) => {
    for (let x = 0; x < row.length; x++) if (row[x] === '1') path += `M${x + 4} ${y + 4}h1v1h-1z`
  })
  return (
    <svg viewBox={`0 0 ${size} ${size}`} role="img" aria-label={label} className="size-48 rounded-lg" shapeRendering="crispEdges">
      <rect width={size} height={size} fill="#fff" />
      <path d={path} fill="#000" />
    </svg>
  )
}

/** Asks for the current password before a change to the second factors. */
function PasswordDialog({
  open,
  title,
  body,
  confirmLabel,
  onClose,
  onSubmit,
  withName,
  danger,
}: {
  open: boolean
  title: string
  body: ReactNode
  confirmLabel: string
  onClose: () => void
  onSubmit: (password: string, name: string) => Promise<unknown>
  withName?: boolean
  danger?: boolean
}) {
  const { t } = useI18n()
  const [pending, setPending] = useState(false)
  const [errors, setErrors] = useState<{ password?: string; name?: string; other?: string }>({})
  const close = () => {
    setErrors({})
    setPending(false)
    onClose()
  }
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const password = String(form.get('current_password') ?? '')
    const name = String(form.get('name') ?? '').trim()
    const found: typeof errors = {}
    if (!password) found.password = t('channels.required')
    if (withName && !name) found.name = t('channels.required')
    setErrors(found)
    if (found.password || found.name) return
    setPending(true)
    try {
      await onSubmit(password, name)
      setPending(false)
      setErrors({})
    } catch (error) {
      setPending(false)
      if (error instanceof ApiError && error.status === 403) setErrors({ password: t('settings.wrongPassword') })
      else if (!passkeyCancelled(error)) setErrors({ other: errorMessage(error, t) })
    }
  }
  const formId = `password-${title.length}-${confirmLabel.length}`
  return (
    <Dialog
      open={open}
      onClose={close}
      title={title}
      description={body}
      size="sm"
      alert={danger}
      footer={
        <>
          <Button onClick={close}>{t('common.cancel')}</Button>
          <Button type="submit" form={formId} variant={danger ? 'danger' : 'primary'} loading={pending}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {open ? (
        <form id={formId} onSubmit={submit} className="space-y-4" noValidate>
          {withName ? (
            <Field label={t('twoFactor.passkeyName')} help={t('twoFactor.passkeyNameHelp')} error={errors.name}>
              <Input name="name" maxLength={64} autoComplete="off" required />
            </Field>
          ) : null}
          <Field label={t('settings.currentPassword')} error={errors.password}>
            <Input name="current_password" type="password" autoComplete="current-password" required />
          </Field>
          {errors.other ? <InlineError>{errors.other}</InlineError> : null}
        </form>
      ) : null}
    </Dialog>
  )
}

/** Shows recovery codes once, to copy or download. */
function RecoveryCodesDialog({ codes, onClose }: { codes: string[] | null; onClose: () => void }) {
  const { t } = useI18n()
  const text = codes?.join('\n') ?? ''
  const download = () => {
    const url = URL.createObjectURL(new Blob([`${t('twoFactor.codesFileHeader')}\n\n${text}\n`], { type: 'text/plain' }))
    const a = document.createElement('a')
    a.href = url
    a.download = 'croncrow-recovery-codes.txt'
    a.click()
    URL.revokeObjectURL(url)
  }
  return (
    <Dialog
      open={codes !== null}
      onClose={onClose}
      title={t('twoFactor.codesTitle')}
      description={t('twoFactor.codesLead')}
      size="sm"
      icon={<KeyRound className="size-5" aria-hidden="true" />}
      footer={
        <Button variant="primary" onClick={onClose}>
          {t('twoFactor.codesSaved')}
        </Button>
      }
    >
      <ul className="grid grid-cols-2 gap-x-6 gap-y-1.5 rounded-lg bg-surface-2 p-4 font-mono text-sm text-fg" translate="no">
        {codes?.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="mt-3 flex flex-wrap gap-2">
        <CopyButton text={text} label={t('twoFactor.copyCodes')} />
        <Button size="sm" onClick={download} icon={<Download className="size-4" aria-hidden="true" />}>
          {t('twoFactor.downloadCodes')}
        </Button>
      </div>
    </Dialog>
  )
}

/** The authenticator app setup: scan, then type a first code. */
function TotpSetupDialog({ setup, onClose, onDone }: { setup: TotpSetup | null; onClose: () => void; onDone: (codes?: string[]) => void }) {
  const { t } = useI18n()
  const [error, setError] = useState<string | null>(null)
  const confirm = useMutation({
    mutationFn: api.confirmTotp,
    onSuccess: (answer) => {
      setError(null)
      onDone(answer?.recovery_codes)
    },
    onError: (err) => setError(err instanceof ApiError && err.status === 400 ? t('twoFactor.wrongCode') : errorMessage(err, t)),
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const code = String(new FormData(event.currentTarget).get('code')).trim()
    if (!code) {
      setError(t('channels.required'))
      return
    }
    confirm.mutate(code)
  }
  const close = () => {
    setError(null)
    onClose()
  }
  return (
    <Dialog
      open={setup !== null}
      onClose={close}
      title={t('twoFactor.appSetupTitle')}
      description={t('twoFactor.appSetupLead')}
      icon={<Smartphone className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={close}>{t('common.cancel')}</Button>
          <Button type="submit" form="totp-confirm" variant="primary" loading={confirm.isPending}>
            {t('twoFactor.turnOn')}
          </Button>
        </>
      }
    >
      {setup ? (
        <div className="space-y-4">
          <div className="flex flex-col items-center gap-3 sm:flex-row sm:items-start">
            <QrCode rows={setup.qr} label={t('twoFactor.qrLabel')} />
            <div className="min-w-0 space-y-2 text-sm text-fg-2">
              <p>{t('twoFactor.manualEntry')}</p>
              <p className="break-all rounded-lg bg-surface-2 px-3 py-2 font-mono text-fg" translate="no">
                {setup.secret.replace(/(.{4})/g, '$1 ').trim()}
              </p>
              <CopyButton text={setup.secret} label={t('twoFactor.copySecret')} />
            </div>
          </div>
          <form id="totp-confirm" onSubmit={submit} noValidate>
            <Field label={t('twoFactor.firstCode')} error={error ?? undefined}>
              <Input
                name="code"
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={8}
                className="tabular tracking-widest sm:w-40"
                placeholder="123456"
                required
              />
            </Field>
          </form>
        </div>
      ) : null}
    </Dialog>
  )
}

type Action = 'setup' | 'disable' | 'codes' | 'passkey' | { remove: number; name: string } | null

/** Two-factor authentication of the signed-in account: authenticator app, passkeys, recovery codes. */
export function TwoFactorPanel() {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const state = useQuery({ queryKey: keys.twoFactor, queryFn: api.twoFactor })
  const [action, setAction] = useState<Action>(null)
  const [setup, setSetup] = useState<TotpSetup | null>(null)
  const [codes, setCodes] = useState<string[] | null>(null)

  // A required setup may just have been done: the session says so, and the
  // app opens. With new recovery codes, only once they are put away.
  const refreshSession = () => queryClient.fetchQuery({ queryKey: keys.session, queryFn: fetchSession, staleTime: 0 })
  const done = async (message: string, newCodes?: string[]) => {
    setAction(null)
    await queryClient.invalidateQueries({ queryKey: keys.twoFactor })
    if (newCodes?.length) setCodes(newCodes)
    else await refreshSession()
    toast.show(message, 'success')
  }

  const icon = <ShieldCheck className="size-4" aria-hidden="true" />
  if (state.isPending) {
    return (
      <Panel id="two-factor" title={t('twoFactor.title')} icon={icon}>
        <LoadingRegion label={t('common.loading')}>
          <Skeleton className="h-32 rounded-lg" />
        </LoadingRegion>
      </Panel>
    )
  }
  if (state.isError) {
    return (
      <Panel id="two-factor" title={t('twoFactor.title')} icon={icon}>
        <ErrorState error={state.error} onRetry={() => state.refetch()} />
      </Panel>
    )
  }
  const s = state.data
  const enabled = s.totp || s.passkeys.length > 0
  const lastFactor = s.required && (s.totp ? 1 : 0) + s.passkeys.length <= 1

  return (
    <Panel
      id="two-factor"
      title={t('twoFactor.title')}
      description={t('twoFactor.lead')}
      icon={icon}
      actions={enabled ? <Badge tone="success">{t('twoFactor.on')}</Badge> : <Badge tone="neutral">{t('twoFactor.off')}</Badge>}
    >
      {!s.available ? (
        <p className="text-sm text-fg-2">{t('twoFactor.ssoOnly')}</p>
      ) : (
        <div className="space-y-5">
          {s.required && !enabled ? <Callout tone="warning">{t('twoFactor.requiredNow')}</Callout> : null}
          <section aria-labelledby="tf-app" className="flex flex-wrap items-center justify-between gap-3">
            <div className="min-w-0">
              <h3 id="tf-app" className="flex items-center gap-2 font-medium text-fg">
                <Smartphone className="size-4 text-fg-3" aria-hidden="true" />
                {t('twoFactor.app')}
              </h3>
              <p className="mt-0.5 text-13 text-fg-3">{s.totp ? t('twoFactor.appOn') : t('twoFactor.appLead')}</p>
            </div>
            {s.totp ? (
              <Button onClick={() => setAction('disable')} disabled={lastFactor} title={lastFactor ? t('twoFactor.lastFactor') : undefined}>
                {t('twoFactor.turnOff')}
              </Button>
            ) : (
              <Button variant="primary" onClick={() => setAction('setup')}>
                {t('twoFactor.setUp')}
              </Button>
            )}
          </section>

          <section aria-labelledby="tf-passkeys" className="space-y-3 border-t border-border pt-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="min-w-0">
                <h3 id="tf-passkeys" className="flex items-center gap-2 font-medium text-fg">
                  <Fingerprint className="size-4 text-fg-3" aria-hidden="true" />
                  {t('twoFactor.passkeys')}
                </h3>
                <p className="mt-0.5 text-13 text-fg-3">{t('twoFactor.passkeysLead')}</p>
              </div>
              {passkeysSupported() ? (
                <Button onClick={() => setAction('passkey')}>{t('twoFactor.addPasskey')}</Button>
              ) : (
                <p className="text-13 text-fg-3">{t('twoFactor.passkeysUnsupported')}</p>
              )}
            </div>
            {s.passkeys.length ? (
              <ul className="divide-y divide-border rounded-lg border border-border">
                {s.passkeys.map((key) => (
                  <li key={key.id} className="flex items-center gap-3 px-3 py-2.5">
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-medium text-fg">{key.name}</p>
                      <p className="text-13 text-fg-3">
                        {t('twoFactor.added')} <RelativeTime value={key.created_at} />
                        {key.last_used_at ? (
                          <>
                            {' · '}
                            {t('twoFactor.lastUsed')} <RelativeTime value={key.last_used_at} />
                          </>
                        ) : null}
                      </p>
                    </div>
                    <IconButton
                      label={t('twoFactor.removePasskey', { name: key.name })}
                      size="sm"
                      disabled={lastFactor}
                      onClick={() => setAction({ remove: key.id, name: key.name })}
                    >
                      <Trash2 className="size-4" aria-hidden="true" />
                    </IconButton>
                  </li>
                ))}
              </ul>
            ) : null}
          </section>

          {enabled ? (
            <section aria-labelledby="tf-codes" className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4">
              <div className="min-w-0">
                <h3 id="tf-codes" className="flex items-center gap-2 font-medium text-fg">
                  <KeyRound className="size-4 text-fg-3" aria-hidden="true" />
                  {t('twoFactor.codes')}
                </h3>
                <p className="mt-0.5 text-13 text-fg-3">{tn('twoFactor.codesLeft', s.recovery_codes_left)}</p>
              </div>
              <Button onClick={() => setAction('codes')}>{t('twoFactor.newCodes')}</Button>
            </section>
          ) : null}
          {lastFactor && enabled ? <p className="text-13 text-fg-3">{t('twoFactor.lastFactor')}</p> : null}
        </div>
      )}

      <PasswordDialog
        open={action === 'setup'}
        title={t('twoFactor.appSetupTitle')}
        body={t('twoFactor.passwordFirst')}
        confirmLabel={t('common.continue')}
        onClose={() => setAction(null)}
        onSubmit={async (password) => {
          const answer = await api.setupTotp(password)
          setAction(null)
          setSetup(answer)
        }}
      />
      <PasswordDialog
        open={action === 'disable'}
        title={t('twoFactor.turnOffTitle')}
        body={t('twoFactor.turnOffBody')}
        confirmLabel={t('twoFactor.turnOff')}
        danger
        onClose={() => setAction(null)}
        onSubmit={async (password) => {
          await api.disableTotp(password)
          await done(t('twoFactor.appRemoved'))
        }}
      />
      <PasswordDialog
        open={action === 'codes'}
        title={t('twoFactor.newCodes')}
        body={t('twoFactor.newCodesBody')}
        confirmLabel={t('twoFactor.newCodes')}
        onClose={() => setAction(null)}
        onSubmit={async (password) => {
          const answer = await api.regenerateRecoveryCodes(password)
          await done(t('twoFactor.codesReplaced'), answer?.recovery_codes)
        }}
      />
      <PasswordDialog
        open={action === 'passkey'}
        title={t('twoFactor.addPasskey')}
        body={t('twoFactor.addPasskeyBody')}
        confirmLabel={t('common.continue')}
        withName
        onClose={() => setAction(null)}
        onSubmit={async (password, name) => {
          const created = await createPasskey(await api.passkeyOptions(password))
          if (!created) return
          const answer = await api.addPasskey({ name, ...created })
          await done(t('twoFactor.passkeyAdded', { name }), answer?.recovery_codes)
        }}
      />
      <PasswordDialog
        open={typeof action === 'object' && action !== null}
        title={t('twoFactor.removePasskey', { name: typeof action === 'object' && action ? action.name : '' })}
        body={t('twoFactor.removePasskeyBody')}
        confirmLabel={t('common.remove')}
        danger
        onClose={() => setAction(null)}
        onSubmit={async (password) => {
          if (typeof action !== 'object' || !action) return
          await api.deletePasskey(action.remove, password)
          await done(t('twoFactor.passkeyRemoved', { name: action.name }))
        }}
      />
      <TotpSetupDialog
        setup={setup}
        onClose={() => setSetup(null)}
        onDone={(newCodes) => {
          setSetup(null)
          void done(t('twoFactor.appAdded'), newCodes)
        }}
      />
      <RecoveryCodesDialog
        codes={codes}
        onClose={() => {
          setCodes(null)
          void refreshSession()
        }}
      />
    </Panel>
  )
}

/** Admins require two-factor authentication for every account that signs in with a password. */
export function SecurityPanel({ settings }: { settings: Settings }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const toggle = useMutation({
    mutationFn: (require_2fa: boolean) => api.updateSettings({ require_2fa }),
    onSuccess: (updated) => {
      queryClient.setQueryData(keys.settings, updated)
      toast.show(updated?.require_2fa ? t('twoFactor.requireOn') : t('twoFactor.requireOff'), 'success')
    },
  })
  return (
    <Panel id="security" title={t('twoFactor.securityTitle')} description={t('twoFactor.securityLead')} icon={<ShieldCheck className="size-4" aria-hidden="true" />}>
      <div className="space-y-3">
        <Switch
          checked={settings.require_2fa ?? false}
          onChange={(value) => toggle.mutate(value)}
          disabled={toggle.isPending}
          label={t('twoFactor.require')}
          description={t('twoFactor.requireHelp')}
        />
        {toggle.isError ? (
          <InlineError>
            {toggle.error instanceof ApiError && toggle.error.status === 409 ? t('twoFactor.requireYoursFirst') : errorMessage(toggle.error, t)}
          </InlineError>
        ) : null}
      </div>
    </Panel>
  )
}
