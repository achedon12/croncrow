import { useState } from 'react'
import { useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Trash2, UserCheck } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { Button } from '../../components/ui/Button'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Callout } from '../../components/ui/States'
import { useToast } from '../../components/ui/toast-context'

/** Forgets a job its host no longer reports, with its history: the team's admins. */
export function DeleteJobButton({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const needsApproval = useRequiresApproval(job.team_id)
  const approvalRequested = useApprovalRequested()
  const remove = useMutation({
    mutationFn: () => api.deleteJob(job.id),
    onSuccess: (answer) => {
      setOpen(false)
      if (isHeld(answer)) {
        approvalRequested()
        return
      }
      queryClient.removeQueries({ queryKey: ['jobs', job.id] })
      void queryClient.invalidateQueries()
      toast.show(t('approvals.jobDeleted', { name: job.label }), 'success')
      navigate('/jobs', { replace: true })
    },
  })
  return (
    <>
      <Button
        variant="danger-ghost"
        icon={<Trash2 className="size-4" aria-hidden="true" />}
        onClick={() => {
          remove.reset()
          setOpen(true)
        }}
      >
        {t('approvals.deleteJob')}
      </Button>
      <ConfirmDialog
        open={open}
        title={t('approvals.deleteJobTitle', { name: job.label })}
        body={t('approvals.deleteJobBody')}
        confirmLabel={t('approvals.deleteJob')}
        onConfirm={() => remove.mutate()}
        onClose={() => setOpen(false)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      >
        {needsApproval ? <Callout icon={UserCheck}>{t('approvals.required')}</Callout> : null}
      </ConfirmDialog>
    </>
  )
}
