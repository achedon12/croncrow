import { useState, type FormEvent } from 'react'
import { Navigate, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, setCsrfToken } from '../lib/api'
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


export function SetupPage() {
  const { t } = useI18n()
  useDocumentTitle(t('setup.title'))
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [fieldErrors, setFieldErrors] = useState<{ password?: string; confirm?: string }>({})

  if (setup.isPending) return <FullPageLoader />
  if (setup.data && !setup.data.needed) return <Navigate to="/login" replace />

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const formElement = event.currentTarget
    const form = new FormData(formElement)
    const password = String(form.get('password'))
    const errors: typeof fieldErrors = {}
    if (password.length < MIN_PASSWORD) errors.password = t('setup.tooShort')
    else if (password !== String(form.get('confirm'))) errors.confirm = t('setup.mismatch')
    setFieldErrors(errors)
    if (errors.password || errors.confirm) {
      formElement.querySelector<HTMLInputElement>(errors.password ? '[name=password]' : '[name=confirm]')?.focus()
      return
    }
    setPending(true)
    setError(null)
    try {
      const session = await api.setup(String(form.get('email')), password)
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
      setError(errorMessage(err, t))
    }
  }

  return (
    <AuthLayout title={t('setup.title')} lead={t('setup.lead')}>
      <form onSubmit={submit} className="space-y-4">
        <Field label={t('setup.email')}>
          <Input name="email" type="email" autoComplete="username" required spellCheck={false} autoCapitalize="none" />
        </Field>
        <Field label={t('setup.password')} help={t('setup.passwordHint')} error={fieldErrors.password}>
          <Input name="password" type="password" autoComplete="new-password" required />
        </Field>
        <Field label={t('setup.confirm')} error={fieldErrors.confirm}>
          <Input name="confirm" type="password" autoComplete="new-password" required />
        </Field>
        {error ? <InlineError>{error}</InlineError> : null}
        <Button type="submit" variant="primary" className="w-full" loading={pending}>
          {pending ? t('setup.submitting') : t('setup.submit')}
        </Button>
      </form>
    </AuthLayout>
  )
}
