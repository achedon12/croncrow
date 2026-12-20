import { useEffect, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CircleAlert, CircleCheck, Hourglass, Lock, Play, UserCheck } from 'lucide-react'
import { api, ApiError } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Host, JobDetail } from '../../lib/types'
import { RUNNABLE_TYPES } from '../../lib/runNow'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Callout } from '../../components/ui/States'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** The error of a run-now request, in words: busy, refused or rate limited. */
function runNowError(error: unknown, t: ReturnType<typeof useI18n>['t']) {
  if (error instanceof ApiError && error.status === 409) return t('runNow.conflict', { message: error.message })
  if (error instanceof ApiError && error.status === 429) return t('runNow.tooMany', { seconds: error.retryAfter ?? 30 })
  return errorMessage(error, t)
}

/** "Run Now", with a confirmation that says what runs, where and as whom. */
export function RunNowButton({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const pending = job.run_now?.state === 'pending'
  const needsApproval = useRequiresApproval(job.team_id)
  const approvalRequested = useApprovalRequested()

  const run = useMutation({
    mutationFn: () => api.runNow(job.id),
    onSuccess: (answer) => {
      if (isHeld(answer)) {
        setOpen(false)
        approvalRequested()
        return
      }
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) =>
        old
          ? {
              ...old,
              run_now: {
                id: answer.instruction_id,
                requested_at: new Date().toISOString(),
                requested_by: '',
                delivered_at: null,
                done_at: null,
                state: 'pending',
                error: '',
              },
            }
          : old,
      )
      void queryClient.invalidateQueries({ queryKey: keys.job(job.id) })
      setOpen(false)
      toast.show(t('runNow.requested'), 'success')
    },
  })

  return (
    <>
      <Button
        icon={<Play className="size-4" aria-hidden="true" />}
        disabled={pending}
        title={pending ? t('runNow.pendingShort') : undefined}
        onClick={() => {
          run.reset()
          setOpen(true)
        }}
      >
        {t('runNow.action')}
      </Button>
      <ConfirmDialog
        open={open}
        danger={false}
        size="md"
        title={t('runNow.title', { name: job.label })}
        body={t('runNow.body')}
        confirmLabel={t('runNow.confirm')}
        onConfirm={() => run.mutate()}
        onClose={() => setOpen(false)}
        pending={run.isPending}
        error={run.isError ? runNowError(run.error, t) : null}
      >
        <div className="space-y-3 text-sm">
          <pre
            className="max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-lg border border-code-border bg-code px-3 py-2.5 font-mono text-[0.8125rem] text-code-fg"
            translate="no"
            aria-label={t('job.command')}
          >
            {job.command}
          </pre>
          <dl className="grid grid-cols-2 gap-3 rounded-lg border border-border bg-surface-2/50 px-3.5 py-3">
            <div className="min-w-0">
              <dt className="text-xs text-fg-3">{t('job.host')}</dt>
              <dd className="mt-0.5 truncate font-medium text-fg" translate="no">
                {job.hostname}
              </dd>
            </div>
            <div className="min-w-0">
              <dt className="text-xs text-fg-3">{t('runNow.asUser')}</dt>
              <dd className="mt-0.5 truncate font-mono text-[0.8125rem] text-fg" translate="no">
                {job.user || 'root'}
              </dd>
            </div>
          </dl>
          <p className="text-13 text-fg-3">{t('runNow.how')}</p>
          {needsApproval ? <Callout icon={UserCheck}>{t('approvals.required')}</Callout> : null}
        </div>
      </ConfirmDialog>
    </>
  )
}

/** Where the latest run-now request stands; refreshes the runs once the agent reported back. */
export function RunNowStatus({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const request = job.run_now
  const stage = request ? `${request.state}-${request.done_at ?? ''}` : ''

  useEffect(() => {
    if (!stage || stage.startsWith('pending')) return
    void queryClient.invalidateQueries({ queryKey: ['jobs', job.id, 'runs'] })
    void queryClient.invalidateQueries({ queryKey: ['jobs', job.id, 'recent'] })
  }, [stage, job.id, queryClient])

  if (!request) return null
  const who = request.requested_by || t('runNow.someone')
  if (request.state === 'failed') {
    return (
      <Callout tone="danger" icon={CircleAlert} role="alert">
        {t('runNow.failed', { error: request.error || t('runNow.noReason') })}
      </Callout>
    )
  }
  if (request.state === 'pending') {
    return (
      <Callout icon={Hourglass} role="status">
        {t('runNow.pending', { user: who })} <RelativeTime value={request.requested_at} className="text-fg-3" />
      </Callout>
    )
  }
  return (
    <Callout icon={request.done_at ? CircleCheck : Play} role="status">
      {request.done_at ? t('runNow.done', { user: who }) : t('runNow.started', { user: who })}
    </Callout>
  )
}

/** For admins, when the job type could run on demand but its host's agent doesn't allow it. */
export function RunNowDisabled({ job, host }: { job: JobDetail; host: Host | undefined }) {
  const { t } = useI18n()
  if (job.runnable || job.removed || !RUNNABLE_TYPES.includes(job.type) || host?.allow_run_now !== false) return null
  return (
    <Callout icon={Lock}>
      <p>{t('runNow.disabled')}</p>
      <pre className="mt-2 inline-block rounded-md border border-border bg-surface px-2 py-1 font-mono text-[0.8125rem] text-fg" translate="no">
        allow_run_now: true
      </pre>
    </Callout>
  )
}
