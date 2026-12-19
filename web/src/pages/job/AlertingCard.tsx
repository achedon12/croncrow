import { useState, type FormEvent } from 'react'
import { BellRing } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { AnomalyAlert, Job, JobDetail, JobSettingsInput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input, Select, Switch } from '../../components/ui/Form'
import { useToast } from '../../components/ui/toast-context'
import { GRACE } from '../../lib/limits'

const GRACE_MIN = GRACE.min
const GRACE_MAX = GRACE.max
const RUNTIME = { min: 1, max: 10080 }
/** Resource alerts: the largest memory in MB, the CPU time in seconds. */
const MEMORY = { min: 1, max: 1_048_576 }
const CPU = { min: 1, max: 2_592_000 }
/** Per-job slow factors: the server's default, off, or one of these. */
const FACTORS = ['default', '0', '2', '3', '5', '10'] as const
/** Which duration anomalies are alerted: none, much longer runs, both ways. */
const ANOMALY_ALERTS: AnomalyAlert[] = ['', 'long', 'both']

export function AlertingCard({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [grace, setGrace] = useState(String(job.grace_minutes))
  const [graceError, setGraceError] = useState<string | null>(null)
  const [runtime, setRuntime] = useState(job.max_runtime_minutes ? String(job.max_runtime_minutes) : '')
  const [runtimeError, setRuntimeError] = useState<string | null>(null)
  const [memory, setMemory] = useState(job.max_memory_mb ? String(job.max_memory_mb) : '')
  const [cpu, setCpu] = useState(job.max_cpu_seconds ? String(job.max_cpu_seconds) : '')
  const [memoryError, setMemoryError] = useState<string | null>(null)
  const [cpuError, setCpuError] = useState<string | null>(null)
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

  const memoryDirty = memory !== (job.max_memory_mb ? String(job.max_memory_mb) : '')
  const cpuDirty = cpu !== (job.max_cpu_seconds ? String(job.max_cpu_seconds) : '')

  /** An empty field clears the limit; anything else must be a whole number in range. */
  const limit = (text: string, range: { min: number; max: number }): number | null | undefined => {
    if (!text.trim()) return null
    const value = Number(text)
    return Number.isInteger(value) && value >= range.min && value <= range.max ? value : undefined
  }

  const submitUsage = (event: FormEvent) => {
    event.preventDefault()
    const mem = limit(memory, MEMORY)
    const secs = limit(cpu, CPU)
    setMemoryError(mem === undefined ? t('settings.range', MEMORY) : null)
    setCpuError(secs === undefined ? t('settings.range', CPU) : null)
    if (mem === undefined || secs === undefined) return
    const body: JobSettingsInput = {}
    if (memoryDirty) body.max_memory_mb = mem
    if (cpuDirty) body.max_cpu_seconds = secs
    save.mutate(body)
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
        <Field label={t('anomaly.alert')} help={t('anomaly.alertHelp')}>
          <Select
            name="anomaly_alert"
            value={job.anomaly_alert ?? ''}
            disabled={save.isPending}
            onChange={(event) => save.mutate({ anomaly_alert: event.target.value as AnomalyAlert })}
            wrapperClassName="sm:w-72"
          >
            {ANOMALY_ALERTS.map((value) => (
              <option key={value} value={value}>
                {t(`anomaly.alert.${value || 'off'}`)}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <form onSubmit={submitUsage} className="mt-5 space-y-3 border-t border-border pt-4" noValidate aria-labelledby="usage-limits-title">
        <div>
          <h3 id="usage-limits-title" className="text-13 font-medium text-fg">
            {t('usage.limits')}
          </h3>
          <p className="mt-0.5 text-13 text-fg-3">{t('usage.limitsHelp')}</p>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label={
              <>
                {t('usage.maxMemory')} <span className="font-normal text-fg-3">({t('usage.mb')})</span>
              </>
            }
            error={memoryError}
            optional={t('common.optional')}
          >
            <Input
              name="max_memory_mb"
              type="number"
              inputMode="numeric"
              min={MEMORY.min}
              max={MEMORY.max}
              value={memory}
              onChange={(event) => setMemory(event.target.value)}
              className="tabular w-32"
              autoComplete="off"
            />
          </Field>
          <Field
            label={
              <>
                {t('usage.maxCpu')} <span className="font-normal text-fg-3">({t('usage.seconds')})</span>
              </>
            }
            error={cpuError}
            optional={t('common.optional')}
          >
            <Input
              name="max_cpu_seconds"
              type="number"
              inputMode="numeric"
              min={CPU.min}
              max={CPU.max}
              value={cpu}
              onChange={(event) => setCpu(event.target.value)}
              className="tabular w-32"
              autoComplete="off"
            />
          </Field>
        </div>
        {memoryDirty || cpuDirty ? (
          <Button
            type="submit"
            size="sm"
            variant="primary"
            loading={save.isPending && (save.variables?.max_memory_mb !== undefined || save.variables?.max_cpu_seconds !== undefined)}
          >
            {t('common.save')}
          </Button>
        ) : null}
      </form>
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
