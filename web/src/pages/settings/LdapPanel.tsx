import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BookUser, Link2Off } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useAuthMethods, useSession } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input } from '../../components/ui/Form'
import { InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

/**
 * Links the signed-in account to its LDAP directory entry: the current
 * password, then the directory name and password. Shown only when LDAP
 * sign-in is on.
 */
export function LdapPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const methods = useAuthMethods()
  const session = useSession()
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
  const link = useMutation({
    mutationFn: api.linkLdap,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: keys.session })
      toast.show(t('ldap.linkedNow', { name: methods.data?.ldap_name || 'LDAP' }), 'success')
    },
    onError: (error) => {
      if (error instanceof ApiError && error.status === 403) setFieldErrors({ current: t('settings.wrongPassword') })
      else if (error instanceof ApiError && error.status === 401) setFieldErrors({ password: t('ldap.invalid') })
    },
  })
  const unlink = useMutation({
    mutationFn: api.unlinkLdap,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: keys.session })
      toast.show(t('ldap.unlinked'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  if (!methods.data?.ldap || !session.data) return null
  const name = methods.data.ldap_name || 'LDAP'

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const body = {
      current_password: String(form.get('ldap_current')),
      username: String(form.get('ldap_username')).trim(),
      password: String(form.get('ldap_password')),
    }
    const found: Record<string, string> = {}
    if (!body.current_password) found.current = t('channels.required')
    if (!body.username) found.username = t('channels.required')
    if (!body.password) found.password = t('channels.required')
    setFieldErrors(found)
    if (Object.keys(found).length === 0) link.mutate(body)
  }

  return (
    <Panel id="ldap" title={t('ldap.title', { name })} description={t('ldap.panelLead', { name })} icon={<BookUser className="size-4" aria-hidden="true" />}>
      {session.data.ldap_linked && session.data.has_password === false ? (
        <p className="text-sm text-fg-2">{t('ldap.only', { name })}</p>
      ) : session.data.ldap_linked ? (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-sm text-fg-2">{t('ldap.linked', { name })}</p>
          <Button onClick={() => unlink.mutate()} loading={unlink.isPending} icon={<Link2Off className="size-4" aria-hidden="true" />}>
            {t('sso.unlink')}
          </Button>
        </div>
      ) : session.data.has_password === false ? (
        <p className="text-sm text-fg-2">{t('ldap.noPassword')}</p>
      ) : (
        <form onSubmit={submit} className="space-y-4" noValidate>
          <Field label={t('settings.currentPassword')} error={fieldErrors.current}>
            <Input name="ldap_current" type="password" autoComplete="current-password" required />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('ldap.username')} help={t('ldap.usernameHelp', { name })} error={fieldErrors.username}>
              <Input name="ldap_username" autoComplete="off" spellCheck={false} autoCapitalize="none" maxLength={256} required />
            </Field>
            <Field label={t('ldap.password', { name })} error={fieldErrors.password}>
              <Input name="ldap_password" type="password" autoComplete="off" required />
            </Field>
          </div>
          {link.isError && Object.keys(fieldErrors).length === 0 ? <InlineError>{errorMessage(link.error, t)}</InlineError> : null}
          <div className="flex justify-end">
            <Button type="submit" variant="primary" loading={link.isPending}>
              {t('ldap.link', { name })}
            </Button>
          </div>
        </form>
      )}
    </Panel>
  )
}
