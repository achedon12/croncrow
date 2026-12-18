import { useEffect, useState, type FormEvent } from 'react'
import { Navigate, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError, setCsrfToken } from '../lib/api'
import { errorMessage } from '../lib/errors'
import { keys } from '../lib/queries'
import { sessionQuery, useSetupStatus } from '../lib/session'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { MIN_PASSWORD } from '../lib/limits'
import { useI18n } from '../i18n/useI18n'
import { Button } from '../components/ui/Button'
import { Field, Input } from '../components/ui/Form'
import { InlineError } from '../components/ui/States'
import { FullPageLoader } from '../components/layout/AppShell'
import { AuthLayout } from './AuthLayout'

/** The setup token from the link the server prints in its log, read once. */
function initialToken() {
  return new URLSearchParams(window.location.search).get('token') ?? ''
}

type FieldErrors = { token?: string; password?: string; confirm?: string }

export function SetupPage() {
  const { t } = useI18n()
  useDocumentTitle(t('setup.title'))
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const [token, setToken] = useState(initialToken)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<FieldErrors>({})

  // The token is a secret: keep it out of the address bar and the history once read.
  useEffect(() => {
    const url = new URL(window.location.href)
    if (!url.searchParams.has('token')) return
    url.searchParams.delete('token')
    window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash)
  }, [])

  if (setup.isPending) return <FullPageLoader />
  if (setup.data && !setup.data.needed) return <Navigate to="/login" replace />

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const formElement = event.currentTarget
    const form = new FormData(formElement)
    const password = String(form.get('password'))
    const errors: FieldErrors = {}
    if (!token.trim()) errors.token = t('setup.tokenMissing')
    if (password.length < MIN_PASSWORD) errors.password = t('setup.tooShort')
    else if (password !== String(form.get('confirm'))) errors.confirm = t('setup.mismatch')
    setFieldErrors(errors)
    const first = (['token', 'password', 'confirm'] as const).find((key) => errors[key])
    if (first) {
      formElement.querySelector<HTMLInputElement>(`[name=${first === 'token' ? 'setup_token' : first}]`)?.focus()
      return
    }
    setPending(true)
    setError(null)
    try {
      const session = await api.setup(token.trim(), String(form.get('email')), password)
      queryClient.setQueryData(keys.setup, { needed: false })
      if (session?.csrf_token) {
        setCsrfToken(session.csrf_token)
        queryClient.setQueryData(keys.session, session)
      } else {
        await queryClient.fetchQuery(sessionQuery)
      }
      navigate('/', { replace: true })
    } catch (err) {
      setPending(false)
      if (err instanceof ApiError && err.status === 403) {
        setFieldErrors({ token: t('setup.tokenInvalid') })
        formElement.querySelector<HTMLInputElement>('[name=setup_token]')?.focus()
      } else {
        setError(errorMessage(err, t))
      }
    }
  }

  return (
    <AuthLayout title={t('setup.title')} lead={t('setup.lead')}>
      <form onSubmit={submit} className="space-y-4" noValidate>
        <Field
          label={t('setup.token')}
          help={
            <>
              {t('setup.tokenHint')}{' '}
              <code className="rounded bg-surface-2 px-1 py-px font-mono text-[0.75rem] text-fg-2" translate="no">
                docker logs croncrow
              </code>
            </>
          }
          error={fieldErrors.token}
        >
          <Input
            name="setup_token"
            value={token}
            onChange={(event) => setToken(event.target.value)}
            autoComplete="off"
            spellCheck={false}
            autoCapitalize="none"
            className="font-mono"
            required
          />
        </Field>
        <Field label={t('setup.email')}>
          <Input name="email" type="email" autoComplete="username" required spellCheck={false} autoCapitalize="none" placeholder="you@example.com" />
        </Field>
        <Field label={t('setup.password')} help={t('setup.passwordHint', { min: MIN_PASSWORD })} error={fieldErrors.password}>
          <Input name="password" type="password" autoComplete="new-password" required />
        </Field>
        <Field label={t('setup.confirm')} error={fieldErrors.confirm}>
          <Input name="confirm" type="password" autoComplete="new-password" required />
        </Field>
        {error ? <InlineError>{error}</InlineError> : null}
        <Button type="submit" variant="primary" className="h-10 w-full" loading={pending}>
          {pending ? t('setup.submitting') : t('setup.submit')}
        </Button>
      </form>
    </AuthLayout>
  )
}
