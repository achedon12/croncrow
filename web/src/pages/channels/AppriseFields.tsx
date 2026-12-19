import { KeyRound, List } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { Field, Input, Segmented, control } from '../../components/ui/Form'
import { APPRISE_URLS_MAX, APPRISE_URLS_SIZE, SECRET_MASK, type AppriseMode } from '../../lib/channels'

/**
 * The mode of an Apprise channel and its settings: a configuration key saved on the Apprise server
 * (and an optional tag), or the services' Apprise URLs. Both are secrets: once saved they come back
 * masked, and are kept as long as they are left as they are.
 */
export function AppriseFields({
  mode,
  onMode,
  config,
  onChange,
  saved,
  errors,
}: {
  mode: AppriseMode
  onMode: (mode: AppriseMode) => void
  config: Record<string, string>
  onChange: (key: string, value: string) => void
  /** The channel's config as the server returned it (undefined for a new channel). */
  saved?: Record<string, string>
  errors: Record<string, string>
}) {
  const { t } = useI18n()
  const kept = (key: string) => saved?.[key] === SECRET_MASK && config[key] === SECRET_MASK
  return (
    <div className="space-y-3">
      <div className="space-y-1.5">
        <p className="text-13 font-medium text-fg">
          {t('apprise.mode')}
        </p>
        <Segmented
          label={t('apprise.mode')}
          value={mode}
          onChange={onMode}
          className="flex w-full sm:inline-flex sm:w-auto"
          options={[
            { value: 'key', label: t('apprise.mode.key'), icon: KeyRound },
            { value: 'urls', label: t('apprise.mode.urls'), icon: List },
          ]}
        />
        <p className="text-xs leading-relaxed text-fg-3">{mode === 'key' ? t('apprise.mode.keyHelp') : t('apprise.mode.urlsHelp')}</p>
      </div>
      {mode === 'key' ? (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={t('apprise.configKey')}
            help={kept('config_key') ? t('channels.secretKept') : t('apprise.configKeyHelp')}
            error={errors.config_key}
          >
            <Input
              name="config_key"
              type="password"
              className="font-mono"
              value={config.config_key ?? ''}
              onChange={(event) => onChange('config_key', event.target.value)}
              onFocus={(event) => {
                if (kept('config_key')) event.currentTarget.select()
              }}
              placeholder="croncrow"
              maxLength={64}
              autoComplete="new-password"
              spellCheck={false}
              required
            />
          </Field>
          <Field label={t('apprise.tag')} optional={t('common.optional')} help={t('apprise.tagHelp')} error={errors.tag}>
            <Input
              name="tag"
              value={config.tag ?? ''}
              onChange={(event) => onChange('tag', event.target.value)}
              placeholder="devops"
              maxLength={256}
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
        </div>
      ) : (
        <Field
          label={t('apprise.urls')}
          help={kept('urls') ? t('apprise.urlsKept') : t('apprise.urlsHelp', { max: APPRISE_URLS_MAX })}
          error={errors.urls}
        >
          <textarea
            name="urls"
            value={config.urls ?? ''}
            onChange={(event) => onChange('urls', event.target.value)}
            onFocus={(event) => {
              if (kept('urls')) event.currentTarget.select()
            }}
            placeholder={'mailto://user:password@example.com\ntgram://bottoken/chatid'}
            rows={4}
            maxLength={APPRISE_URLS_SIZE}
            spellCheck={false}
            autoComplete="off"
            className={cn(control, 'py-2 font-mono text-[0.8125rem] leading-relaxed sm:text-xs', kept('urls') && 'tracking-widest')}
          />
        </Field>
      )}
    </div>
  )
}
