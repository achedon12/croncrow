import { useState, type FormEvent } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '../lib/api'
import { errorMessage } from '../lib/errors'
import { keys } from '../lib/queries'
import { safeNext, sessionQuery, useSetupStatus } from '../lib/session'
import { useDocumentTitle } from '../lib/useDocumentTitle'
import { useI18n } from '../i18n/useI18n'
import { Button } from '../components/ui/Button'
import { Field, Input } from '../components/ui/Form'
import { Callout, InlineError } from '../components/ui/States'
import { Clock } from 'lucide-react'
import { FullPageLoader } from '../components/layout/AppShell'
import { AuthLayout } from './AuthLayout'

export function LoginPage() {
  const { t } = useI18n()
  useDocumentTitle(t('login.title'))
  const [params] = useSearchParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)

  if (setup.isPending) return <FullPageLoader />
  if (setup.data?.needed) return <Navigate to="/setup" replace />
  if (queryClient.getQueryData(keys.session)) return <Navigate to={safeNext(params.get('next'))} replace />

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    setPending(true)
    setError(null)
    try {
      await api.login(String(form.get('email')), String(form.get('password')))
      await queryClient.fetchQuery(sessionQuery)
      navigate(safeNext(params.get('next')), { replace: true })
    } catch (err) {
      setPending(false)
      if (err instanceof ApiError && (err.status === 401 || err.status === 400)) setError(t('login.invalid'))
      else if (err instanceof ApiError && err.status === 429) setError(t('login.rateLimited'))
      else setError(errorMessage(err, t))
    }
  }

  return (
    <AuthLayout title={t('login.title')} lead={t('login.lead')}>
      <form onSubmit={submit} className="space-y-4">
        {params.get('expired') && !error ? (
          <Callout role="status" icon={Clock}>
            {t('login.expired')}
          </Callout>
        ) : null}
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
    </AuthLayout>
  )
}
