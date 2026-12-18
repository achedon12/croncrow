import { useState, type FormEvent } from 'react'
import { Fingerprint } from 'lucide-react'
import { api, ApiError } from '../lib/api'
import { errorMessage } from '../lib/errors'
import { getPasskey, passkeyCancelled, passkeysSupported } from '../lib/passkeys'
import type { TwoFactorMethods } from '../lib/types'
import { useI18n } from '../i18n/useI18n'
import { Button } from '../components/ui/Button'
import { Field, Input } from '../components/ui/Form'
import { InlineError } from '../components/ui/States'

/**
 * The second step of a password sign-in on an account with two-factor
 * authentication: a code from the authenticator app, a passkey, or a
 * recovery code. `onDone` opens the app; `onExpired` goes back to the
 * password.
 */
export function TwoFactorLogin({ methods, onDone, onExpired }: { methods: TwoFactorMethods; onDone: () => void; onExpired: () => void }) {
  const { t } = useI18n()
  const [mode, setMode] = useState<'totp' | 'recovery'>(methods.totp ? 'totp' : 'recovery')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const passkey = methods.passkey && passkeysSupported()

  const fail = (err: unknown) => {
    setPending(false)
    if (err instanceof ApiError && err.status === 410) onExpired()
    else if (err instanceof ApiError && err.status === 401) setError(mode === 'totp' ? t('twoFactor.wrongCode') : t('twoFactor.wrongRecovery'))
    else if (err instanceof ApiError && err.status === 429) setError(t('login.rateLimited'))
    else setError(errorMessage(err, t))
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const value = String(new FormData(event.currentTarget).get('code')).trim()
    if (!value) {
      setError(t('channels.required'))
      return
    }
    setPending(true)
    setError(null)
    try {
      await api.loginTwoFactor(mode === 'totp' ? { code: value } : { recovery_code: value })
      onDone()
    } catch (err) {
      fail(err)
    }
  }

  const usePasskey = async () => {
    setPending(true)
    setError(null)
    try {
      const assertion = await getPasskey(await api.loginPasskeyOptions())
      if (!assertion) {
        setPending(false)
        return
      }
      await api.loginPasskey(assertion)
      onDone()
    } catch (err) {
      if (passkeyCancelled(err)) {
        setPending(false)
        return
      }
      if (err instanceof ApiError && err.status === 401) {
        setPending(false)
        setError(t('twoFactor.passkeyRefused'))
        return
      }
      fail(err)
    }
  }

  const showForm = methods.totp || methods.recovery
  return (
    <div className="space-y-4">
      <p className="text-sm text-fg-2">
        {mode === 'totp' ? t('twoFactor.loginLead') : t('twoFactor.recoveryLead')}
      </p>
      {passkey ? (
        <Button
          variant={methods.totp ? 'secondary' : 'primary'}
          className="h-10 w-full"
          onClick={usePasskey}
          disabled={pending}
          icon={<Fingerprint className="size-4" aria-hidden="true" />}
        >
          {t('twoFactor.usePasskey')}
        </Button>
      ) : null}
      {passkey && showForm ? (
        <div className="flex items-center gap-3 text-xs text-fg-3" aria-hidden="true">
          <span className="h-px flex-1 bg-border" />
          {t('login.or')}
          <span className="h-px flex-1 bg-border" />
        </div>
      ) : null}
      {showForm ? (
        <form key={mode} onSubmit={submit} className="space-y-4" noValidate>
          <Field label={mode === 'totp' ? t('twoFactor.code') : t('twoFactor.recoveryCode')}>
            <Input
              name="code"
              autoComplete={mode === 'totp' ? 'one-time-code' : 'off'}
              inputMode={mode === 'totp' ? 'numeric' : 'text'}
              maxLength={mode === 'totp' ? 8 : 32}
              spellCheck={false}
              autoCapitalize="none"
              className="tabular tracking-widest"
              placeholder={mode === 'totp' ? '123456' : 'xxxxx-xxxxx'}
              required
            />
          </Field>
          {error ? <InlineError>{error}</InlineError> : null}
          <Button type="submit" variant="primary" className="h-10 w-full" loading={pending}>
            {t('twoFactor.verify')}
          </Button>
        </form>
      ) : error ? (
        <InlineError>{error}</InlineError>
      ) : null}
      <div className="flex flex-wrap justify-between gap-2 text-sm">
        {methods.totp && methods.recovery ? (
          <button
            type="button"
            className="font-medium text-accent-text hover:underline"
            onClick={() => {
              setMode(mode === 'totp' ? 'recovery' : 'totp')
              setError(null)
            }}
          >
            {mode === 'totp' ? t('twoFactor.useRecovery') : t('twoFactor.useApp')}
          </button>
        ) : (
          <span />
        )}
        <button type="button" className="text-fg-3 hover:text-fg hover:underline" onClick={onExpired}>
          {t('twoFactor.back')}
        </button>
      </div>
    </div>
  )
}
