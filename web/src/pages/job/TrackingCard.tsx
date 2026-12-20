import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, Hourglass, Lock, Radar, ShieldCheck, UserCheck } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Host, JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Callout } from '../../components/ui/States'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { useToast } from '../../components/ui/toast-context'
import { trackingBlocker, wrappedCommand } from '../../lib/tracking'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'

/** What full tracking gives, in three short lines. */
function Benefits() {
  const { t } = useI18n()
  return (
    <ul className="space-y-1.5 text-13 text-fg-2">
      {[t('tracking.benefit1'), t('tracking.benefit2'), t('tracking.benefit3')].map((line) => (
        <li key={line} className="flex items-start gap-2">
          <Check className="mt-0.5 size-3.5 shrink-0 text-success" aria-hidden="true" />
          {line}
        </li>
      ))}
    </ul>
  )
}

export function TrackingCard({ job, host }: { job: JobDetail; host: Host | undefined }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const blocker = trackingBlocker(job, host, t)
  const enabling = !job.full_tracking
  const needsApproval = useRequiresApproval(job.team_id)
  const approvalRequested = useApprovalRequested()

  const mutation = useMutation({
    mutationFn: () => api.setFullTracking(job.id, enabling),
    onSuccess: (answer) => {
      if (isHeld(answer)) {
        setConfirm(false)
        approvalRequested()
        return
      }
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) => (old ? { ...old, full_tracking_pending: true } : old))
      void queryClient.invalidateQueries({ queryKey: keys.job(job.id) })
      setConfirm(false)
      toast.show(t('tracking.requested'), 'success')
    },
  })

  const status = job.full_tracking_pending ? (
    <Badge tone="info" icon={Hourglass}>
      {t('tracking.pending')}
    </Badge>
  ) : job.full_tracking ? (
    <Badge tone="success" icon={ShieldCheck}>
      {t('tracking.on')}
    </Badge>
  ) : (
    <Badge tone="neutral" icon={Radar}>
      {t('tracking.off')}
    </Badge>
  )

  return (
    <Panel
      id="tracking"
      title={t('tracking.title')}
      icon={<Radar className="size-4" aria-hidden="true" />}
      actions={job.trackable ? status : null}
      className="h-full"
    >
      {!job.trackable ? (
        <p className="text-sm text-fg-2">{blocker}</p>
      ) : (
        <div className="space-y-4 text-sm">
          <p className="text-fg-2">
            {job.full_tracking_pending ? t('tracking.pendingHelp') : job.full_tracking ? t('tracking.activeWhat') : t('tracking.what')}
          </p>
          {!job.full_tracking && !job.full_tracking_pending ? <Benefits /> : null}
          {job.tracking_error ? (
            <Callout tone="danger" role="alert">
              {t('tracking.agentError', { error: job.tracking_error })}
            </Callout>
          ) : null}
          {blocker ? <Callout icon={Lock}>{blocker}</Callout> : null}
          <Button
            variant={enabling ? 'primary' : 'secondary'}
            disabled={Boolean(blocker) || job.full_tracking_pending}
            onClick={() => {
              mutation.reset()
              setConfirm(true)
            }}
          >
            {enabling ? t('tracking.enable') : t('tracking.disable')}
          </Button>
        </div>
      )}

      <ConfirmDialog
        open={confirm}
        danger={false}
        title={enabling ? t('tracking.enableTitle') : t('tracking.disableTitle')}
        body={enabling ? t('tracking.what') : t('tracking.disableBody')}
        confirmLabel={enabling ? t('tracking.enable') : t('tracking.disable')}
        onConfirm={() => mutation.mutate()}
        onClose={() => setConfirm(false)}
        pending={mutation.isPending}
        error={mutation.isError ? errorMessage(mutation.error, t) : null}
      >
        {enabling ? (
          <div className="space-y-3 text-sm text-fg-2">
            <p>{t('tracking.how')}</p>
            <pre
              className="whitespace-pre-wrap break-all rounded-lg border border-code-border bg-code px-3 py-2.5 font-mono text-[0.8125rem] text-code-fg"
              translate="no"
            >
              {wrappedCommand(job)}
            </pre>
            <p>{t('tracking.keeps')}</p>
          </div>
        ) : null}
        {needsApproval ? (
          <Callout icon={UserCheck} className={enabling ? 'mt-3' : undefined}>
            {t('approvals.required')}
          </Callout>
        ) : null}
      </ConfirmDialog>
    </Panel>
  )
}
