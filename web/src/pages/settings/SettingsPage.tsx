import { useId, useRef, useState, type FormEvent, type KeyboardEvent } from 'react'
import { useSearchParams } from 'react-router'
import { BellRing, FileCode2, KeyRound, Network, Palette, Server, UserRound, Users, Waypoints } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useHealth, useSettings } from '../../lib/queries'
import { useSession, fetchSession, useIsAdmin } from '../../lib/session'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useI18n } from '../../i18n/useI18n'
import type { Settings } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select } from '../../components/ui/Form'
import { ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { LanguagePicker, ModePicker, ThemePicker } from '../../components/layout/Appearance'
import { AUDIT_RETENTION, GRACE, MIN_PASSWORD, RETENTION } from '../../lib/limits'
import { isHttpUrl } from '../../lib/channels'
import { ApiTokensPanel } from './ApiTokensPanel'
import { SsoPanel } from './SsoPanel'
import { LdapPanel } from './LdapPanel'
import { NotificationsPanel } from './NotificationsPanel'
import { DigestPanel } from './DigestPanel'
import { StatsPanel } from './StatsPanel'
import { BackupsPanel } from './BackupsPanel'
import { UsersPanel } from './UsersPanel'
import { SecurityPanel, TwoFactorPanel } from './TwoFactorPanel'
import { ConfigPanel } from './ConfigPanel'
import { IcalFeedsPanel } from './IcalFeedsPanel'
import { ScimPanel } from './ScimPanel'
import { ExportPanel } from './ExportPanel'

/** Factors offered for unusually slow runs; 0 is off. */
const SLOW_FACTORS = [0, 2, 3, 5, 10] as const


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
      toast.show(t('settings.accountSaved'), 'success')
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
    <Panel id="account" title={t('settings.account')} description={t('settings.accountLead')}>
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
    </Panel>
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
      toast.show(t('settings.serverSaved'), 'success')
    },
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const retention = Number(form.get('retention_days'))
    const grace = Number(form.get('default_grace_minutes'))
    const publicUrl = String(form.get('public_url')).trim().replace(/\/+$/, '')
    const slowFactor = Number(form.get('slow_factor'))
    const auditDays = Number(form.get('audit_retention_days'))
    const found: Record<string, string> = {}
    if (!Number.isInteger(auditDays) || auditDays < AUDIT_RETENTION.min || auditDays > AUDIT_RETENTION.max)
      found.audit_retention_days = t('settings.range', AUDIT_RETENTION)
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
    save.mutate({ retention_days: retention, default_grace_minutes: grace, public_url: publicUrl, slow_factor: slowFactor, audit_retention_days: auditDays })
  }

  return (
    <Panel id="server" title={t('settings.server')} description={t('settings.serverLead')}>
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
                {t('settings.retention')} <span className="font-normal text-fg-3">({t('settings.days')})</span>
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
              className="tabular"
              autoComplete="off"
            />
          </Field>
          <Field
            label={
              <>
                {t('settings.defaultGrace')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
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
              className="tabular"
              autoComplete="off"
            />
          </Field>
        </div>
        <Field
          label={
            <>
              {t('settings.auditRetention')} <span className="font-normal text-fg-3">({t('settings.days')})</span>
            </>
          }
          help={t('settings.auditRetentionHelp')}
          error={errors.audit_retention_days}
        >
          <Input
            name="audit_retention_days"
            type="number"
            inputMode="numeric"
            min={AUDIT_RETENTION.min}
            max={AUDIT_RETENTION.max}
            defaultValue={settings.audit_retention_days ?? 365}
            className="tabular sm:w-40"
            autoComplete="off"
          />
        </Field>
        <Field label={t('settings.slowFactor')} help={t('settings.slowFactorHelp')}>
          <Select name="slow_factor" defaultValue={String(settings.slow_factor ?? 0)} wrapperClassName="sm:w-72">
            {SLOW_FACTORS.map((factor) => (
              <option key={factor} value={factor}>
                {factor ? t('settings.slowFactorTimes', { factor }) : t('settings.slowFactorOff')}
              </option>
            ))}
          </Select>
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
        <div className="flex justify-end">
          <Button type="submit" variant="primary" loading={save.isPending}>
            {save.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Panel>
  )
}

function AppearancePanel() {
  const { t } = useI18n()
  const health = useHealth()
  const languageId = useId()
  return (
    <div className="space-y-5">
      <Panel id="theme" title={t('prefs.theme')} description={t('settings.themeLead')}>
        <ThemePicker />
      </Panel>
      <div className="grid gap-5 md:grid-cols-2">
        <Panel id="mode" title={t('prefs.mode')} description={t('settings.modeLead')}>
          <ModePicker className="w-full [&>button]:flex-1" />
        </Panel>
        <Panel id="language" title={t('prefs.language')} description={t('settings.languageLead')}>
          <label htmlFor={languageId} className="sr-only">
            {t('prefs.language')}
          </label>
          <LanguagePicker id={languageId} />
        </Panel>
      </div>
      {health.data ? <p className="tabular px-1 text-xs text-fg-3">{t('settings.version', { version: health.data.version })}</p> : null}
    </div>
  )
}

const ALL_TABS = [
  { id: 'appearance', icon: Palette, label: 'settings.appearance', adminOnly: false },
  { id: 'notifications', icon: BellRing, label: 'push.tab', adminOnly: false },
  { id: 'server', icon: Server, label: 'settings.server', adminOnly: true },
  { id: 'users', icon: Users, label: 'users.title', adminOnly: true },
  { id: 'tokens', icon: KeyRound, label: 'apiTokens.title', adminOnly: true },
  { id: 'provisioning', icon: Network, label: 'scim.tab', adminOnly: true },
  { id: 'export', icon: Waypoints, label: 'export.tab', adminOnly: true },
  { id: 'configuration', icon: FileCode2, label: 'config.title', adminOnly: true },
  { id: 'account', icon: UserRound, label: 'settings.account', adminOnly: false },
] as const

type TabId = (typeof ALL_TABS)[number]['id']

export function SettingsPage() {
  const { t } = useI18n()
  useDocumentTitle(t('settings.title'))
  const settings = useSettings()
  const isAdmin = useIsAdmin()
  const TABS = ALL_TABS.filter((tab) => isAdmin || !tab.adminOnly)
  const [params, setParams] = useSearchParams()
  const tabs = useRef<HTMLDivElement>(null)
  const current: TabId = TABS.some((tab) => tab.id === params.get('tab')) ? (params.get('tab') as TabId) : 'appearance'

  const select = (id: TabId, focus = false) => {
    setParams(id === 'appearance' ? {} : { tab: id }, { replace: true })
    if (focus) tabs.current?.querySelector<HTMLButtonElement>(`#tab-${id}`)?.focus()
  }

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const index = TABS.findIndex((tab) => tab.id === current)
    let next = -1
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (index + 1) % TABS.length
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (index - 1 + TABS.length) % TABS.length
    else if (event.key === 'Home') next = 0
    else if (event.key === 'End') next = TABS.length - 1
    if (next < 0) return
    event.preventDefault()
    select(TABS[next]!.id, true)
  }

  return (
    <>
      <PageHeader title={t('settings.title')} lead={t('settings.lead')} />
      <div className="grid items-start gap-6 lg:grid-cols-[13rem_minmax(0,1fr)] xl:gap-10">
        <div
          ref={tabs}
          role="tablist"
          aria-label={t('settings.title')}
          className="scroll-thin -mx-4 flex gap-1 overflow-x-auto border-b border-border px-4 lg:sticky lg:top-24 lg:mx-0 lg:flex-col lg:overflow-visible lg:border-b-0 lg:px-0"
        >
          {TABS.map(({ id, icon: Icon, label }) => {
            const active = id === current
            return (
              <button
                key={id}
                id={`tab-${id}`}
                type="button"
                role="tab"
                aria-selected={active}
                aria-controls={`panel-${id}`}
                tabIndex={active ? 0 : -1}
                onClick={() => select(id)}
                onKeyDown={onKeyDown}
                className={cn(
                  'relative flex h-10 shrink-0 items-center gap-2 px-3 text-sm font-medium transition-colors duration-150 lg:h-9 lg:rounded-lg',
                  active
                    ? 'text-fg after:absolute after:inset-x-2 after:-bottom-px after:h-0.5 after:rounded-full after:bg-accent lg:bg-surface lg:shadow-xs lg:ring-1 lg:ring-border lg:after:hidden'
                    : 'text-fg-3 hover:text-fg lg:hover:bg-surface-2',
                )}
              >
                <Icon className={cn('size-4', active && 'text-accent-text')} aria-hidden="true" />
                {t(label)}
              </button>
            )
          })}
        </div>
        <div id={`panel-${current}`} role="tabpanel" aria-labelledby={`tab-${current}`} className="min-w-0 max-w-3xl">
          {current === 'appearance' ? (
            <AppearancePanel />
          ) : current === 'server' ? (
            settings.isPending ? (
              <LoadingRegion label={t('common.loading')}>
                <Skeleton className="h-80 rounded-xl" />
              </LoadingRegion>
            ) : settings.isError ? (
              <ErrorState error={settings.error} onRetry={() => settings.refetch()} />
            ) : (
              <div className="space-y-5">
                <ServerForm settings={settings.data} />
                <SecurityPanel settings={settings.data} />
                <DigestPanel settings={settings.data} />
                <BackupsPanel settings={settings.data} />
                <StatsPanel />
              </div>
            )
          ) : current === 'notifications' ? (
            <NotificationsPanel />
          ) : current === 'users' ? (
            <UsersPanel />
          ) : current === 'tokens' ? (
            <ApiTokensPanel />
          ) : current === 'provisioning' ? (
            <ScimPanel />
          ) : current === 'export' ? (
            <ExportPanel />
          ) : current === 'configuration' ? (
            <ConfigPanel />
          ) : (
            <div className="space-y-5">
              <AccountForm />
              <TwoFactorPanel />
              <SsoPanel />
              <LdapPanel />
              <IcalFeedsPanel />
            </div>
          )}
        </div>
      </div>
    </>
  )
}
