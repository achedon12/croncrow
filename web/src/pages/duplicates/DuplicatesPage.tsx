import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CheckCheck, Copy, CopyCheck, Undo2 } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { useDuplicates } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useScheduleText } from '../../lib/useScheduleText'
import { useFormat } from '../../lib/useFormat'
import { atLeast, teamRoleIn, useSession } from '../../lib/session'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { DuplicateGroup } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Card } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { Field, Switch, control } from '../../components/ui/Form'
import { Badge, JobStatusBadge, TypeTag } from '../../components/ui/Badge'
import { EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** The most characters of a note, as the server allows. */
export const DUPLICATE_NOTE_MAX = 500

function MarkDialog({ group, onClose }: { group: DuplicateGroup; onClose: () => void }) {
  const { t, tn } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [note, setNote] = useState('')
  const tooLong = [...note].length > DUPLICATE_NOTE_MAX
  const save = useMutation({
    mutationFn: () => api.markDuplicateIntended(group.fingerprint, note.trim()),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['duplicates'] })
      toast.show(t('duplicates.marked'), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (!tooLong) save.mutate()
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('duplicates.markTitle')}
      description={tn('duplicates.markLead', group.hosts)}
      icon={<CopyCheck className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="duplicate-form" variant="primary" loading={save.isPending} disabled={tooLong}>
            {t('duplicates.mark')}
          </Button>
        </>
      }
    >
      <form id="duplicate-form" onSubmit={submit} className="space-y-3">
        <Field
          label={t('duplicates.note')}
          optional={t('common.optional')}
          help={t('duplicates.noteHelp')}
          error={tooLong ? t('duplicates.noteTooLong', { max: DUPLICATE_NOTE_MAX }) : undefined}
        >
          <textarea value={note} onChange={(event) => setNote(event.target.value)} rows={3} className={cn(control, 'h-auto py-2')} />
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function Group({ group, onMark }: { group: DuplicateGroup; onMark: () => void }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const toast = useToast()
  const queryClient = useQueryClient()
  const session = useSession().data
  const human = useScheduleText({ schedule: group.schedule, type: group.type })
  const canEdit = session?.role === 'admin' || group.jobs.every((j) => atLeast(teamRoleIn(session, j.team_id), 'editor'))
  const unmark = useMutation({
    mutationFn: () => api.unmarkDuplicateIntended(group.fingerprint),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['duplicates'] })
      toast.show(t('duplicates.unmarked'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  return (
    <Card className="overflow-hidden" role="article" aria-label={group.command}>
      <div className="flex flex-col gap-3 border-b border-border px-4 py-3.5 sm:flex-row sm:items-start sm:justify-between sm:px-5">
        <div className="min-w-0 flex-1 space-y-1.5">
          <details className="group">
            <summary className="cursor-pointer list-none font-mono text-13 text-fg [&::-webkit-details-marker]:hidden" translate="no">
              <span className="line-clamp-2 break-all group-open:line-clamp-none">{group.command}</span>
            </summary>
          </details>
          <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-13 text-fg-3">
            <TypeTag type={group.type} />
            <span>{human ?? group.schedule}</span>
            {human ? (
              <code className="font-mono text-xs" translate="no">
                {group.schedule}
              </code>
            ) : null}
            <span translate="no">{group.timezone}</span>
            <Badge tone={group.intended ? 'neutral' : 'warning'}>{tn('duplicates.hosts', group.hosts)}</Badge>
          </p>
        </div>
        {canEdit ? (
          group.intended ? (
            <Button size="sm" icon={<Undo2 className="size-4" aria-hidden="true" />} loading={unmark.isPending} onClick={() => unmark.mutate()}>
              {t('duplicates.unmark')}
            </Button>
          ) : (
            <Button size="sm" icon={<CheckCheck className="size-4" aria-hidden="true" />} onClick={onMark}>
              {t('duplicates.mark')}
            </Button>
          )
        ) : null}
      </div>
      {group.intended ? (
        <p className="border-b border-border bg-surface-2 px-4 py-2 text-13 text-fg-2 sm:px-5">
          {t('duplicates.intendedBy', { actor: group.intended.actor || t('duplicates.someone'), date: f.shortDateTime(group.intended.at) })}
          {group.intended.note ? <span className="block wrap-break-word text-fg">{group.intended.note}</span> : null}
        </p>
      ) : null}
      <ul className="divide-y divide-border">
        {group.jobs.map((job) => (
          <li key={job.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 sm:px-5">
            <Link to={`/hosts/${job.host_id}`} className="min-w-0 font-medium text-fg hover:underline" translate="no">
              {job.hostname}
            </Link>
            <Link to={`/jobs/${job.id}`} className="text-13 text-fg-3 hover:text-fg hover:underline">
              {t('duplicates.openJob')}
            </Link>
            {job.user ? (
              <span className="text-xs text-fg-3" translate="no">
                {job.user}
              </span>
            ) : null}
            <span className="ml-auto flex items-center gap-2">
              <JobStatusBadge status={job.status} />
              {job.last_run_at ? <RelativeTime value={job.last_run_at} className="text-xs text-fg-3" /> : null}
            </span>
          </li>
        ))}
      </ul>
    </Card>
  )
}

/** Duplicates: the same command on the same schedule on several hosts. */
export function DuplicatesPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('duplicates.title'))
  const [showIntended, setShowIntended] = useState(false)
  const duplicates = useDuplicates(showIntended)
  const [marking, setMarking] = useState<DuplicateGroup | null>(null)
  const items = duplicates.data?.items ?? []
  const open = items.filter((g) => !g.intended).length
  const intended = duplicates.data?.intended ?? 0
  return (
    <>
      <PageHeader
        title={t('duplicates.title')}
        lead={duplicates.data && open ? tn('duplicates.count', open) : t('duplicates.lead')}
        back={{ to: '/jobs', label: t('nav.jobs') }}
      />
      <div className="mb-4">
        <Switch
          checked={showIntended}
          onChange={setShowIntended}
          label={t('duplicates.showIntended')}
          description={tn('duplicates.intendedCount', intended)}
        />
      </div>
      {duplicates.isPending ? (
        <Card>
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={3} />
          </LoadingRegion>
        </Card>
      ) : duplicates.isError ? (
        <Card>
          <ErrorState error={duplicates.error} onRetry={() => duplicates.refetch()} />
        </Card>
      ) : items.length === 0 ? (
        <Card>
          <EmptyState icon={Copy} title={t('duplicates.emptyTitle')} body={t('duplicates.emptyBody')} />
        </Card>
      ) : (
        <div className="space-y-4">
          {items.map((group) => (
            <Group key={group.fingerprint} group={group} onMark={() => setMarking(group)} />
          ))}
        </div>
      )}
      {marking ? <MarkDialog key={marking.fingerprint} group={marking} onClose={() => setMarking(null)} /> : null}
    </>
  )
}
