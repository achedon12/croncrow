import { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, Hourglass, ShieldCheck, Undo2, X } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { useApprovalText } from '../../lib/approvals'
import { useI18n } from '../../i18n/useI18n'
import type { ApprovalRequest, ApprovalSource, ApprovalStatus } from '../../lib/types'
import type { Tone } from '../ui/status'
import { Badge } from '../ui/Badge'
import { Button } from '../ui/Button'
import { ConfirmDialog } from '../ui/ConfirmDialog'
import { Field, Input } from '../ui/Form'
import { RelativeTime } from '../ui/RelativeTime'
import { useToast } from '../ui/toast-context'

const NOTE_MAX = 500

const STATUS_TONE: Record<ApprovalStatus, Tone> = {
  pending: 'info',
  approved: 'success',
  failed: 'danger',
  rejected: 'warning',
  cancelled: 'neutral',
  expired: 'neutral',
}

export function ApprovalStatusBadge({ status }: { status: ApprovalStatus }) {
  const { t } = useI18n()
  return (
    <Badge tone={STATUS_TONE[status]} icon={status === 'pending' ? Hourglass : status === 'approved' ? ShieldCheck : undefined}>
      {t(`approvals.status.${status}`)}
    </Badge>
  )
}

/** Approve, reject or cancel one request: what the signed-in user may do of it. */
function Actions({ request }: { request: ApprovalRequest }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const text = useApprovalText()
  const canAnswer = useCan(request.team_id, 'editor') && !request.mine
  const [answering, setAnswering] = useState<'approve' | 'reject' | null>(null)
  const [note, setNote] = useState('')
  const done = (answer: ApprovalRequest) => {
    void queryClient.invalidateQueries({ queryKey: keys.approvals })
    void queryClient.invalidateQueries({ queryKey: ['jobs'] })
    void queryClient.invalidateQueries({ queryKey: keys.hosts })
    setAnswering(null)
    setNote('')
    if (answer.status === 'failed') toast.show(t('approvals.failed', { reason: answer.result }), 'error')
    else toast.show(t(`approvals.done.${answer.status === 'approved' ? 'approved' : answer.status === 'rejected' ? 'rejected' : 'cancelled'}`), 'success')
  }
  const answer = useMutation({
    mutationFn: (kind: 'approve' | 'reject') => (kind === 'approve' ? api.approveRequest(request.id, note.trim()) : api.rejectRequest(request.id, note.trim())),
    onSuccess: done,
  })
  const cancel = useMutation({
    mutationFn: () => api.cancelRequest(request.id),
    onSuccess: done,
    onError: (err) => toast.show(errorMessage(err, t), 'error'),
  })
  if (request.status !== 'pending') return null
  return (
    <div className="flex flex-wrap items-center gap-2" role="group" aria-label={t('approvals.actionsFor', { what: text(request) })}>
      {canAnswer ? (
        <>
          <Button
            size="sm"
            variant="primary"
            icon={<Check className="size-4" aria-hidden="true" />}
            onClick={() => {
              answer.reset()
              setAnswering('approve')
            }}
          >
            {t('approvals.approve')}
          </Button>
          <Button
            size="sm"
            icon={<X className="size-4" aria-hidden="true" />}
            onClick={() => {
              answer.reset()
              setAnswering('reject')
            }}
          >
            {t('approvals.reject')}
          </Button>
        </>
      ) : null}
      {request.mine ? (
        <Button size="sm" icon={<Undo2 className="size-4" aria-hidden="true" />} loading={cancel.isPending} onClick={() => cancel.mutate()}>
          {t('approvals.cancel')}
        </Button>
      ) : null}
      <ConfirmDialog
        open={answering !== null}
        danger={answering === 'approve' && request.action.startsWith('delete_')}
        title={answering === 'approve' ? t('approvals.approveTitle') : t('approvals.rejectTitle')}
        body={text(request)}
        confirmLabel={answering === 'approve' ? t('approvals.approve') : t('approvals.reject')}
        onConfirm={() => answering && answer.mutate(answering)}
        onClose={() => setAnswering(null)}
        pending={answer.isPending}
        error={answer.isError ? errorMessage(answer.error, t) : null}
      >
        <div className="space-y-3 text-sm text-fg-2">
          {answering === 'approve' ? <p>{t('approvals.approveBody')}</p> : null}
          <Field label={t('approvals.note')} help={t('approvals.noteHelp')}>
            <Input name="note" value={note} maxLength={NOTE_MAX} onChange={(event) => setNote(event.target.value)} autoComplete="off" />
          </Field>
        </div>
      </ConfirmDialog>
    </div>
  )
}

/** Who asked, when, and until when it waits (or who answered). */
function Facts({ request }: { request: ApprovalRequest }) {
  const { t } = useI18n()
  const who = request.mine ? t('approvals.you') : request.requested_by || t('approvals.someone')
  return (
    <p className="text-13 text-fg-3">
      {t('approvals.askedBy', { who })} <RelativeTime value={request.created_at} />
      {request.status === 'pending' ? (
        <>
          {' · '}
          {t('approvals.expires')} <RelativeTime value={request.expires_at} />
        </>
      ) : request.decided_at && request.status !== 'expired' ? (
        <>
          {' · '}
          {request.status === 'cancelled' ? t('approvals.cancelledWhen') : t('approvals.answeredBy', { who: request.decided_by || t('approvals.someone') })}{' '}
          <RelativeTime value={request.decided_at} />
        </>
      ) : null}
      {request.note ? <span className="block text-fg-2">“{request.note}”</span> : null}
      {request.status === 'failed' && request.result ? <span className="block text-danger">{request.result}</span> : null}
    </p>
  )
}

/** Requests, one per row, with what the signed-in user may do of each. */
/** The page listing each kind of source a request may delete. */
const SOURCE_PAGES: Record<ApprovalSource, string> = { github_repo: '/github', gitlab_project: '/gitlab', gitea_repo: '/gitea' }

export function ApprovalList({ requests, showTarget = true }: { requests: ApprovalRequest[]; showTarget?: boolean }) {
  const text = useApprovalText()
  return (
    <ul className="divide-y divide-border">
      {requests.map((request) => {
        const source = request.source_id != null && request.source_type ? SOURCE_PAGES[request.source_type] : null
        const link = request.job_id ? `/jobs/${request.job_id}` : request.host_id ? `/hosts/${request.host_id}` : source
        return (
          <li key={request.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
            <div className="min-w-0 flex-1 basis-64">
              <p className="flex flex-wrap items-center gap-2 text-sm font-medium text-fg">
                {showTarget && link ? (
                  <Link to={link} className="hover:underline">
                    {text(request)}
                  </Link>
                ) : (
                  <span>{text(request)}</span>
                )}
                <ApprovalStatusBadge status={request.status} />
                <span className="text-13 font-normal text-fg-3" translate="no">
                  {request.team_name}
                </span>
              </p>
              <Facts request={request} />
            </div>
            <Actions request={request} />
          </li>
        )
      })}
    </ul>
  )
}
