import { useState, type FormEvent } from 'react'
import { BellRing } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Job, JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input, Switch } from '../../components/ui/Form'
import { useToast } from '../../components/ui/toast-context'
import { GRACE } from '../../lib/limits'

const GRACE_MIN = GRACE.min
const GRACE_MAX = GRACE.max

export function AlertingCard({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [grace, setGrace] = useState(String(job.grace_minutes))
  const [graceError, setGraceError] = useState<string | null>(null)

  const save = useMutation({
    mutationFn: (body: { grace_minutes?: number | null; muted?: boolean }) => api.updateJob(job.id, body),
    onSuccess: (updated: Job | undefined) => {
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) =>
        old && updated ? { ...old, ...updated, next_runs: old.next_runs } : old,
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
