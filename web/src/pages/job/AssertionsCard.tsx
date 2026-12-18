import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Regex } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { Job, JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Field, Input } from '../../components/ui/Form'
import { Callout, InlineError } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

/** The longest pattern the server takes. */
export const PATTERN_MAX = 512

/** Jobs whose runs have no output to check: crontab lines without full tracking, and what is read from a cron log. */
function lacksOutput(job: JobDetail) {
  return !job.full_tracking && (job.type === 'cron' || job.type === 'anacron' || job.type === 'run-parts')
}

function PatternField({
  name,
  label,
  help,
  value,
  onChange,
  readOnly,
}: {
  name: string
  label: string
  help: string
  value: string
  onChange: (value: string) => void
  readOnly: boolean
}) {
  const { t } = useI18n()
  const over = value.length > PATTERN_MAX
  return (
    <Field
      label={label}
      optional={t('common.optional')}
      help={
        <>
          {help}{' '}
          <span className={cn('tabular', over && 'font-medium text-danger')}>{t('assertions.length', { count: value.length, max: PATTERN_MAX })}</span>
        </>
      }
    >
      <Input
        name={name}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        maxLength={PATTERN_MAX}
        readOnly={readOnly}
        placeholder={readOnly ? t('assertions.none') : undefined}
        className="font-mono"
        autoComplete="off"
        spellCheck={false}
        translate="no"
      />
    </Field>
  )
}

/** Output assertions: a pattern the output must match, and one it must not. */
export function AssertionsCard({ job, editable }: { job: JobDetail; editable: boolean }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [success, setSuccess] = useState(job.output_success_pattern ?? '')
  const [failure, setFailure] = useState(job.output_failure_pattern ?? '')

  const save = useMutation({
    mutationFn: () => api.updateJob(job.id, { output_success_pattern: success.trim(), output_failure_pattern: failure.trim() }),
    onSuccess: (updated: Job | undefined) => {
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) =>
        old && updated ? { ...old, output_success_pattern: updated.output_success_pattern, output_failure_pattern: updated.output_failure_pattern } : old,
      )
      toast.show(t('assertions.saved'), 'success')
    },
  })

  const dirty = success.trim() !== (job.output_success_pattern ?? '') || failure.trim() !== (job.output_failure_pattern ?? '')
  const submit = (event: FormEvent) => {
    event.preventDefault()
    save.mutate()
  }
  const error = save.isError
    ? save.error instanceof ApiError && save.error.status === 400
      ? t('assertions.invalid', { message: save.error.message })
      : errorMessage(save.error, t)
    : null

  return (
    <Panel id="assertions" title={t('assertions.title')} description={t('assertions.lead')} icon={<Regex className="size-4" aria-hidden="true" />} className="h-full">
      <form onSubmit={submit} className="space-y-4" noValidate>
        {lacksOutput(job) ? <Callout tone="warning">{t('assertions.noOutput')}</Callout> : null}
        <PatternField
          name="output_success_pattern"
          label={t('assertions.success')}
          help={t('assertions.successHelp')}
          value={success}
          onChange={setSuccess}
          readOnly={!editable}
        />
        <PatternField
          name="output_failure_pattern"
          label={t('assertions.failure')}
          help={t('assertions.failureHelp')}
          value={failure}
          onChange={setFailure}
          readOnly={!editable}
        />
        <p className="text-xs text-fg-3">{t('assertions.syntax')}</p>
        {error ? <InlineError>{error}</InlineError> : null}
        {editable ? (
          <div className="flex justify-end">
            <Button type="submit" variant="primary" size="sm" disabled={!dirty} loading={save.isPending}>
              {t('common.save')}
            </Button>
          </div>
        ) : null}
      </form>
    </Panel>
  )
}
