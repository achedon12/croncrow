import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Hourglass, Lock, Radar, ShieldCheck, TriangleAlert } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { Host, JobDetail } from '../../lib/types'
import { Section } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { useToast } from '../../components/ui/toast-context'
import { trackingBlocker, wrappedCommand } from '../../lib/tracking'

export function TrackingCard({ job, host }: { job: JobDetail; host: Host | undefined }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const blocker = trackingBlocker(job, host, t)
  const enabling = !job.full_tracking

  const mutation = useMutation({
    mutationFn: () => api.setFullTracking(job.id, enabling),
    onSuccess: () => {
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) => (old ? { ...old, full_tracking_pending: true } : old))
      void queryClient.invalidateQueries({ queryKey: keys.job(job.id) })
      setConfirm(false)
      toast.show(t('tracking.requested'))
    },
  })

  const status = job.full_tracking_pending ? (
    <Badge tone="info" icon={Hourglass}>
      {t('tracking.pending')}
    </Badge>
  ) : job.full_tracking ? (
    <Badge tone="ok" icon={ShieldCheck}>
      {t('tracking.on')}
    </Badge>
  ) : (
    <Badge tone="neutral" icon={Radar}>
      {t('tracking.off')}
    </Badge>
  )

  return (
    <Section id="tracking" title={t('tracking.title')} actions={job.trackable ? status : null}>
      {!job.trackable ? (
        <p className="text-sm leading-relaxed text-muted">{blocker}</p>
      ) : (
        <div className="space-y-4 text-sm leading-relaxed">
          {job.full_tracking_pending ? (
            <p className="text-muted">{t('tracking.pendingHelp')}</p>
          ) : (
            <p className="text-muted">{job.full_tracking ? t('tracking.activeWhat') : t('tracking.what')}</p>
          )}
          {job.tracking_error ? (
            <p role="alert" className="flex items-start gap-2 rounded-lg bg-danger-soft px-3 py-2.5 text-danger">
              <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
              <span>{t('tracking.agentError', { error: job.tracking_error })}</span>
            </p>
          ) : null}
          {blocker ? (
            <p className="flex items-start gap-2 rounded-lg bg-subtle px-3 py-2.5 text-fg">
              <Lock className="mt-0.5 size-4 shrink-0 text-muted" aria-hidden="true" />
              <span>{blocker}</span>
            </p>
          ) : null}
          <Button
            variant={enabling ? 'primary' : 'secondary'}
            className="w-full"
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
          <div className="space-y-3 text-sm leading-relaxed text-muted">
            <p>{t('tracking.how')}</p>
            <pre className="whitespace-pre-wrap break-all rounded-lg bg-subtle px-3 py-2.5 font-mono text-[0.8125rem] text-fg">
              {wrappedCommand(job)}
            </pre>
            <p>{t('tracking.keeps')}</p>
          </div>
        ) : null}
      </ConfirmDialog>
    </Section>
  )
}
