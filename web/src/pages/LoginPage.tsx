import { useState, type FormEvent } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '../lib/api'
import { errorMessage } from '../lib/errors'
import { keys } from '../lib/queries'
import { safeNext, sessionQuery, useAuthMethods, useSetupStatus } from '../lib/session'
import { ldapErrorKey } from '../lib/ldap'
import { ssoErrorKey } from '../lib/sso'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useI18n } from '../i18n/useI18n'
import { Button, ButtonAnchor } from '../components/ui/Button'
import { Field, Input } from '../components/ui/Form'
import { Callout, InlineError } from '../components/ui/States'
import { BookUser, Clock, KeyRound } from 'lucide-react'
import { FullPageLoader } from '../components/layout/AppShell'
import { AuthLayout } from './AuthLayout'
import { TwoFactorLogin } from './TwoFactorLogin'
import type { TwoFactorMethods } from '../lib/types'

export function LoginPage() {
  const { t } = useI18n()
  useDocumentTitle(t('login.title'))
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const methods = useAuthMethods()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [secondFactor, setSecondFactor] = useState<TwoFactorMethods | null>(null)
  const [mode, setMode] = useState<'ldap' | 'password'>('ldap')

  if (setup.isPending || methods.isPending) return <FullPageLoader />
  if (setup.data?.needed) return <Navigate to="/setup" replace />
  if (queryClient.getQueryData(keys.session)) return <Navigate to={safeNext(params.get('next'))} replace />

  const next = safeNext(params.get('next'))
  // Without an answer, the password form is the way in.
  const sso = methods.data?.sso ?? false
  const ldap = methods.data?.ldap ?? false
  const ldapName = methods.data?.ldap_name || 'LDAP'
  const password = (!sso && !ldap) || (methods.data?.password ?? true)
  // With LDAP, its form comes first; the password form is a click away.
  const showLdap = ldap && (mode === 'ldap' || !password)
  const ssoError = ssoErrorKey(params.get('sso_error'))

  const enter = async () => {
    await queryClient.fetchQuery(sessionQuery)
    navigate(next, { replace: true })
  }

  if (secondFactor) {
    return (
      <AuthLayout title={t('twoFactor.loginTitle')} lead={t('twoFactor.loginSub')}>
        <TwoFactorLogin
          methods={secondFactor}
          onDone={() => void enter()}
          onExpired={() => {
            setSecondFactor(null)
            setError(t('twoFactor.expired'))
          }}
        />
      </AuthLayout>
    )
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setPending(true)
    setError(null)
    try {
      const answer = await api.login(String(form.get('email')), String(form.get('password')))
      if (answer?.two_factor) {
        setPending(false)
        setSecondFactor(answer.two_factor)
        return
      }
      await enter()
    } catch (err) {
      setPending(false)
      if (err instanceof ApiError && (err.status === 401 || err.status === 400)) setError(t('login.invalid'))
      else if (err instanceof ApiError && err.status === 429) setError(t('login.rateLimited'))
      else setError(errorMessage(err, t))
    }
  }

  const submitLdap = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setPending(true)
    setError(null)
    try {
      const answer = await api.loginLdap(String(form.get('username')).trim(), String(form.get('password')))
      if (answer?.two_factor) {
        setPending(false)
        setSecondFactor(answer.two_factor)
        return
      }
      await enter()
    } catch (err) {
      setPending(false)
      if (err instanceof ApiError && (err.status === 401 || err.status === 400)) setError(t('ldap.invalid'))
      else if (err instanceof ApiError && err.status === 429) setError(t('login.rateLimited'))
      else if (err instanceof ApiError && err.status === 403) setError(t(ldapErrorKey(err.code)))
      else if (err instanceof ApiError && err.status === 503) setError(t('ldap.unavailable'))
      else setError(errorMessage(err, t))
    }
  }

  const switchMode = (to: 'ldap' | 'password') => {
    setMode(to)
    setError(null)
  }

  return (
    <AuthLayout title={t('login.title')} lead={password ? t('login.lead') : t('login.ssoLead')}>
      <div className="space-y-4">
        {params.get('expired') && !error && !ssoError ? (
          <Callout role="status" icon={Clock}>
            {t('login.expired')}
          </Callout>
        ) : null}
        {ssoError && !error ? <InlineError>{t(ssoError)}</InlineError> : null}
        {sso ? (
          <ButtonAnchor
            href={`/api/oidc/login?next=${encodeURIComponent(next)}`}
            variant={password ? 'secondary' : 'primary'}
            className="h-10 w-full"
            icon={<KeyRound className="size-4" aria-hidden="true" />}
          >
            {t('login.sso', { name: methods.data?.sso_name || 'SSO' })}
          </ButtonAnchor>
        ) : null}
        {sso && (password || ldap) ? (
          <div className="flex items-center gap-3 text-xs text-fg-3" aria-hidden="true">
            <span className="h-px flex-1 bg-border" />
            {t('login.or')}
            <span className="h-px flex-1 bg-border" />
          </div>
        ) : null}
        {ldap && password ? (
          <div className="grid grid-cols-2 gap-1 rounded-lg border border-border bg-surface-2 p-1" role="group" aria-label={t('ldap.methods')}>
            {(['ldap', 'password'] as const).map((m) => (
              <button
                key={m}
                type="button"
                aria-pressed={(m === 'ldap') === showLdap}
                onClick={() => switchMode(m)}
                className={`min-h-9 truncate rounded-md px-2 text-13 font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
                  (m === 'ldap') === showLdap ? 'bg-surface text-fg shadow-xs' : 'text-fg-3 hover:text-fg'
                }`}
              >
                {m === 'ldap' ? ldapName : t('ldap.emailMode')}
              </button>
            ))}
          </div>
        ) : null}
        {showLdap ? (
          <form onSubmit={submitLdap} className="space-y-4">
            <Field label={t('ldap.username')} help={t('ldap.usernameHelp', { name: ldapName })}>
              <Input name="username" autoComplete="username" required spellCheck={false} autoCapitalize="none" maxLength={256} />
            </Field>
            <Field label={t('login.password')}>
              <Input name="password" type="password" autoComplete="current-password" required />
            </Field>
            {error ? <InlineError>{error}</InlineError> : null}
            <Button type="submit" variant="primary" className="h-10 w-full" loading={pending} icon={<BookUser className="size-4" aria-hidden="true" />}>
              {pending ? t('login.submitting') : t('login.sso', { name: ldapName })}
            </Button>
          </form>
        ) : password ? (
          <form onSubmit={submit} className="space-y-4">
            <Field label={t('login.email')}>
              <Input name="email" type="email" autoComplete="username" required spellCheck={false} autoCapitalize="none" placeholder="you@example.com" />
            </Field>
            <Field label={t('login.password')}>
              <Input name="password" type="password" autoComplete="current-password" required />
            </Field>
            {error ? <InlineError>{error}</InlineError> : null}
            <Button type="submit" variant="primary" className="h-10 w-full" loading={pending}>
              {pending ? t('login.submitting') : t('login.submit')}
            </Button>
          </form>
        ) : null}
      </div>
    </AuthLayout>
  )
}
