import { useState, type FormEvent } from 'react'
import { BellRing } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Job, JobDetail, JobSettingsInput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select, Switch } from '../../components/ui/Form'
import { useToast } from '../../components/ui/toast-context'
import { GRACE } from '../../lib/limits'

const GRACE_MIN = GRACE.min
const GRACE_MAX = GRACE.max
const RUNTIME = { min: 1, max: 10080 }
/** Per-job slow factors: the server's default, off, or one of these. */
const FACTORS = ['default', '0', '2', '3', '5', '10'] as const

export function AlertingCard({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [grace, setGrace] = useState(String(job.grace_minutes))
  const [graceError, setGraceError] = useState<string | null>(null)
  const [runtime, setRuntime] = useState(job.max_runtime_minutes ? String(job.max_runtime_minutes) : '')
  const [runtimeError, setRuntimeError] = useState<string | null>(null)
  const factorValue = job.slow_factor_is_default !== false ? 'default' : String(job.slow_factor ?? 0)

  const save = useMutation({
    mutationFn: (body: JobSettingsInput) => api.updateJob(job.id, body),
    onSuccess: (updated: Job | undefined) => {
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) =>
        old && updated ? { ...old, ...updated, next_runs: old.next_runs, median_duration_ms: old.median_duration_ms } : old,
      )
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      toast.show(t('job.settingsSaved'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    const value = Number(grace)
    if (!Number.isInteger(value) || value < GRACE_MIN || value > GRACE_MAX) {
      setGraceError(t('settings.range', { min: GRACE_MIN, max: GRACE_MAX }))
      return
    }
    setGraceError(null)
    save.mutate({ grace_minutes: value })
  }

  const dirty = grace !== String(job.grace_minutes)
  const runtimeDirty = runtime !== (job.max_runtime_minutes ? String(job.max_runtime_minutes) : '')

  const submitRuntime = (event: FormEvent) => {
    event.preventDefault()
    if (!runtime.trim()) {
      setRuntimeError(null)
      save.mutate({ max_runtime_minutes: null })
      return
    }
    const value = Number(runtime)
    if (!Number.isInteger(value) || value < RUNTIME.min || value > RUNTIME.max) {
      setRuntimeError(t('settings.range', RUNTIME))
      return
    }
    setRuntimeError(null)
    save.mutate({ max_runtime_minutes: value })
  }

  return (
    <Panel id="alerting" title={t('job.settings')} icon={<BellRing className="size-4" aria-hidden="true" />} className="h-full">
      <form onSubmit={submit} className="space-y-3" noValidate>
        <Field
          label={
            <>
              {t('job.grace')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
            </>
          }
          help={t('job.graceHelp')} error={graceError}>
          <Input
            name="grace_minutes"
            type="number"
            inputMode="numeric"
            min={GRACE_MIN}
            max={GRACE_MAX}
            value={grace}
            onChange={(event) => setGrace(event.target.value)}
            className="tabular w-28"
            autoComplete="off"
          />
        </Field>
        <div className="flex min-h-9 flex-wrap items-center gap-2">
          {dirty ? (
            <Button type="submit" size="sm" variant="primary" loading={save.isPending && typeof save.variables?.grace_minutes === 'number'}>
              {t('common.save')}
            </Button>
          ) : job.grace_is_default ? (
            <span className="text-[0.8125rem] text-fg-3">{t('job.graceDefault')}</span>
          ) : job.grace_is_default === false ? (
            <Button
              size="sm"
              variant="ghost"
              loading={save.isPending && save.variables?.grace_minutes === null}
              onClick={() => save.mutate({ grace_minutes: null })}
            >
              {t('job.graceReset')}
            </Button>
          ) : null}
        </div>
      </form>
      <div className="mt-5 space-y-4 border-t border-border pt-4">
        <form onSubmit={submitRuntime} className="space-y-3" noValidate>
          <Field
            label={
              <>
                {t('job.maxRuntime')} <span className="font-normal text-fg-3">({t('job.minutes')})</span>
              </>
            }
            help={t('job.maxRuntimeHelp')}
            error={runtimeError}
            optional={t('common.optional')}
          >
            <Input
              name="max_runtime_minutes"
              type="number"
              inputMode="numeric"
              min={RUNTIME.min}
              max={RUNTIME.max}
              value={runtime}
              onChange={(event) => setRuntime(event.target.value)}
              className="tabular w-28"
              autoComplete="off"
            />
          </Field>
          {runtimeDirty ? (
            <Button type="submit" size="sm" variant="primary" loading={save.isPending && save.variables?.max_runtime_minutes !== undefined}>
              {t('common.save')}
            </Button>
          ) : null}
        </form>
        <Field label={t('job.slowFactor')} help={t('job.slowFactorHelp')}>
          <Select
            name="slow_factor"
            value={factorValue}
            disabled={save.isPending}
            onChange={(event) => {
              const value = event.target.value
              save.mutate({ slow_factor: value === 'default' ? null : Number(value) })
            }}
            wrapperClassName="sm:w-72"
          >
            {FACTORS.map((value) => (
              <option key={value} value={value}>
                {value === 'default'
                  ? t('job.slowFactorDefault', {
                      value: job.slow_factor_is_default !== false && job.slow_factor ? t('settings.slowFactorTimes', { factor: job.slow_factor }) : t('settings.slowFactorOff'),
                    })
                  : value === '0'
                    ? t('settings.slowFactorOff')
                    : t('settings.slowFactorTimes', { factor: value })}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <div className="mt-5 border-t border-border pt-4">
        <Switch
          checked={job.muted}
          onChange={(muted) => save.mutate({ muted })}
          disabled={save.isPending}
          label={t('job.muted')}
          description={t('job.mutedHelp')}
        />
      </div>
    </Panel>
  )
}
