import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useHealth, useSettings } from '../../lib/queries'
import { useSession, fetchSession } from '../../lib/session'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useI18n } from '../../i18n/useI18n'
import type { Settings } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Section } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input } from '../../components/ui/Form'
import { ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { LanguageSwitcher, ThemeSwitcher } from '../../components/layout/Preferences'
import { GRACE, MIN_PASSWORD, RETENTION } from '../../lib/limits'
import { isHttpUrl } from '../../lib/channels'


function AccountForm() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const session = useSession()
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formKey, setFormKey] = useState(0)

  const save = useMutation({
    mutationFn: api.updateAccount,
    onSuccess: async () => {
      await queryClient.fetchQuery({ queryKey: keys.session, queryFn: fetchSession })
      setFormKey((k) => k + 1)
      toast.show(t('settings.accountSaved'))
    },
    onError: (error) => {
      if (error instanceof ApiError && (error.status === 401 || error.status === 403)) {
        setErrors({ current_password: t('settings.wrongPassword') })
      }
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const email = String(form.get('email')).trim()
    const current = String(form.get('current_password'))
    const next = String(form.get('new_password'))
    const confirm = String(form.get('confirm_password'))
    const found: Record<string, string> = {}
    if (!current) found.current_password = t('channels.required')
    if (next && next.length < MIN_PASSWORD) found.new_password = t('setup.tooShort')
    else if (next !== confirm) found.confirm_password = t('setup.mismatch')
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLInputElement>(`[name=${first}]`)?.focus()
      return
    }
    save.mutate({
      current_password: current,
      ...(email && email !== session.data?.email ? { email } : {}),
      ...(next ? { new_password: next } : {}),
    })
  }

  return (
    <Section id="account" title={t('settings.account')} description={t('settings.accountLead')}>
      <form key={formKey} onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('settings.email')}>
          <Input
            name="email"
            type="email"
            autoComplete="username"
            defaultValue={session.data?.email}
            spellCheck={false}
            autoCapitalize="none"
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('settings.newPassword')} help={t('settings.newPasswordHelp')} error={errors.new_password}>
            <Input name="new_password" type="password" autoComplete="new-password" />
          </Field>
          <Field label={t('settings.confirmPassword')} error={errors.confirm_password}>
            <Input name="confirm_password" type="password" autoComplete="new-password" />
          </Field>
        </div>
        <Field label={t('settings.currentPassword')} help={t('settings.currentPasswordHelp')} error={errors.current_password}>
          <Input name="current_password" type="password" autoComplete="current-password" required />
        </Field>
        {save.isError && !errors.current_password ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Section>
  )
}

function ServerForm({ settings }: { settings: Settings }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [errors, setErrors] = useState<Record<string, string>>({})

  const save = useMutation({
    mutationFn: api.updateSettings,
    onSuccess: (updated, sent) => {
      queryClient.setQueryData(keys.settings, updated ?? sent)
      toast.show(t('settings.serverSaved'))
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const retention = Number(form.get('retention_days'))
    const grace = Number(form.get('default_grace_minutes'))
    const publicUrl = String(form.get('public_url')).trim().replace(/\/+$/, '')
    const found: Record<string, string> = {}
    if (!Number.isInteger(retention) || retention < RETENTION.min || retention > RETENTION.max)
      found.retention_days = t('settings.range', RETENTION)
    if (!Number.isInteger(grace) || grace < GRACE.min || grace > GRACE.max)
      found.default_grace_minutes = t('settings.range', GRACE)
    if (publicUrl && !isHttpUrl(publicUrl)) found.public_url = t('channels.invalidUrl')
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLInputElement>(`[name=${first}]`)?.focus()
      return
    }
    save.mutate({ retention_days: retention, default_grace_minutes: grace, public_url: publicUrl })
  }

  return (
    <Section id="server" title={t('settings.server')} description={t('settings.serverLead')}>
      <form onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('settings.publicUrl')} help={t('settings.publicUrlHelp')} error={errors.public_url}>
          <Input
            name="public_url"
            type="url"
            inputMode="url"
            defaultValue={settings.public_url}
            placeholder={t('settings.publicUrlPlaceholder')}
            autoComplete="off"
            spellCheck={false}
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={
              <>
                {t('settings.retention')} <span className="font-normal text-muted">({t('settings.days')})</span>
              </>
            }
            help={t('settings.retentionHelp')}
            error={errors.retention_days}
          >
            <Input
              name="retention_days"
              type="number"
              inputMode="numeric"
              min={RETENTION.min}
              max={RETENTION.max}
              defaultValue={settings.retention_days}
              className="tabular-nums"
              autoComplete="off"
            />
          </Field>
          <Field
            label={
              <>
                {t('settings.defaultGrace')} <span className="font-normal text-muted">({t('job.minutes')})</span>
              </>
            }
            help={t('settings.defaultGraceHelp')}
            error={errors.default_grace_minutes}
          >
            <Input
              name="default_grace_minutes"
              type="number"
              inputMode="numeric"
              min={GRACE.min}
              max={GRACE.max}
              defaultValue={settings.default_grace_minutes}
              className="tabular-nums"
              autoComplete="off"
            />
          </Field>
        </div>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Section>
  )
}

function Preferences() {
  const { t } = useI18n()
  const health = useHealth()
  return (
    <Section id="preferences" title={t('settings.preferences')} description={t('settings.preferencesLead')}>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-1.5">
          <p className="text-sm font-medium text-fg">{t('prefs.language')}</p>
          <LanguageSwitcher />
        </div>
        <div className="space-y-1.5">
          <p className="text-sm font-medium text-fg">{t('prefs.theme')}</p>
          <ThemeSwitcher />
        </div>
      </div>
      {health.data ? (
        <p className="mt-5 border-t border-line pt-4 text-xs text-muted tabular-nums">
          {t('settings.version', { version: health.data.version })}
        </p>
      ) : null}
    </Section>
  )
}

export function SettingsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('settings.title'))
  const settings = useSettings()

  return (
    <>
      <PageHeader title={t('settings.title')} />
      <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-2">
        <div className="space-y-6">
          {settings.isPending ? (
            <LoadingRegion label={t('common.loading')}>
              <Skeleton className="h-80 rounded-xl" />
            </LoadingRegion>
          ) : settings.isError ? (
            <ErrorState error={settings.error} onRetry={() => settings.refetch()} />
          ) : (
            <ServerForm settings={settings.data} />
          )}
          <Preferences />
        </div>
        <AccountForm />
      </div>
    </>
  )
}
