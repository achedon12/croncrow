import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { KeyRound, Link2Off } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useAuthMethods, useSession } from '../../lib/session'
import { leaveTo, ssoErrorKey } from '../../lib/sso'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input } from '../../components/ui/Form'
import { Callout, InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

/**
 * Links the signed-in account to its identity at the single sign-on
 * provider: the current password, then signing in there. Shown only when
 * single sign-on is on.
 */
export function SsoPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const methods = useAuthMethods()
  const session = useSession()
  const [params] = useSearchParams()
  const [passwordError, setPasswordError] = useState<string | null>(null)
  const link = useMutation({
    mutationFn: api.linkSso,
    onSuccess: ({ url }) => leaveTo(url),
    onError: (error) => {
      if (error instanceof ApiError && error.status === 403) setPasswordError(t('settings.wrongPassword'))
    },
  })
  const unlink = useMutation({
    mutationFn: api.unlinkSso,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: keys.session })
      toast.show(t('sso.unlinked'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  if (!methods.data?.sso || !session.data) return null
  const name = methods.data.sso_name || 'SSO'
  const error = ssoErrorKey(params.get('sso_error'))

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const current = String(new FormData(event.currentTarget).get('sso_password'))
    if (!current) {
      setPasswordError(t('channels.required'))
      return
    }
    setPasswordError(null)
    link.mutate(current)
  }

  return (
    <Panel id="sso" title={t('sso.title')} description={t('sso.lead', { name })} icon={<KeyRound className="size-4" aria-hidden="true" />}>
      <div className="space-y-4">
        {error ? <InlineError>{t(error)}</InlineError> : null}
        {params.get('sso') === 'linked' && !error && session.data.sso_linked ? (
          <Callout role="status">{t('sso.linkedNow', { name })}</Callout>
        ) : null}
        {session.data.has_password === false ? (
          <p className="text-sm text-fg-2">{t('sso.only', { name })}</p>
        ) : session.data.sso_linked ? (
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-sm text-fg-2">{t('sso.linked', { name })}</p>
            <Button onClick={() => unlink.mutate()} loading={unlink.isPending} icon={<Link2Off className="size-4" aria-hidden="true" />}>
              {t('sso.unlink')}
            </Button>
          </div>
        ) : (
          <form onSubmit={submit} className="space-y-4" noValidate>
            <Field label={t('settings.currentPassword')} help={t('sso.passwordHelp', { name })} error={passwordError ?? undefined}>
              <Input name="sso_password" type="password" autoComplete="current-password" required />
            </Field>
            {link.isError && !passwordError ? <InlineError>{errorMessage(link.error, t)}</InlineError> : null}
            <div className="flex justify-end">
              <Button type="submit" variant="primary" loading={link.isPending}>
                {t('sso.link', { name })}
              </Button>
            </div>
          </form>
        )}
      </div>
    </Panel>
  )
}
