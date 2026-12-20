import { useState } from 'react'
import { useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link2, Pencil, RefreshCw, Trash2, UserCheck } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'
import { keys } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { SNIPPET_KINDS, snippets, type SnippetKind } from '../../lib/checks'
import type { JobDetail } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Segmented } from '../../components/ui/Form'
import { CodeBox } from '../../components/ui/CodeBox'
import { Callout } from '../../components/ui/States'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { useToast } from '../../components/ui/toast-context'
import { CheckForm } from './CheckForm'

/** A push check's ping URL, how to call it, and its settings. */
export function PingPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [kind, setKind] = useState<SnippetKind>('curl')
  const [editing, setEditing] = useState(false)
  const [confirm, setConfirm] = useState<'rotate' | 'delete' | null>(null)
  const url = job.check?.ping_url ?? ''

  const rotate = useMutation({
    mutationFn: () => api.rotateCheck(job.id),
    onSuccess: (updated) => {
      queryClient.setQueryData(keys.job(job.id), updated)
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      setConfirm(null)
      toast.show(t('checks.rotated'), 'success')
    },
  })
  const approvalRequested = useApprovalRequested()
  const needsApproval = useRequiresApproval(job.team_id)
  const remove = useMutation({
    mutationFn: () => api.deleteCheck(job.id),
    onSuccess: (answer) => {
      if (isHeld(answer)) {
        setConfirm(null)
        approvalRequested()
        return
      }
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      toast.show(t('checks.deleted', { name: job.label }), 'success')
      navigate('/checks', { replace: true })
    },
  })

  const code = snippets(url, job.label)
  return (
    <Panel
      id="ping"
      title={t('checks.pingUrl')}
      description={t('checks.pingLead')}
      icon={<Link2 className="size-4" aria-hidden="true" />}
      actions={
        <>
          <Button size="sm" variant="ghost" icon={<Pencil className="size-4" aria-hidden="true" />} onClick={() => setEditing(true)}>
            {t('common.edit')}
          </Button>
          <Button size="sm" variant="ghost" icon={<RefreshCw className="size-4" aria-hidden="true" />} onClick={() => setConfirm('rotate')}>
            {t('checks.rotate')}
          </Button>
          <Button size="sm" variant="danger-ghost" icon={<Trash2 className="size-4" aria-hidden="true" />} onClick={() => setConfirm('delete')}>
            {t('common.delete')}
          </Button>
        </>
      }
    >
      <CodeBox text={url} prompt={false} testId="ping-url" label={t('checks.pingUrl')} />
      <dl className="mt-3 grid gap-x-6 gap-y-1.5 text-13 sm:grid-cols-2">
        {(
          [
            ['', 'checks.urlSuccess'],
            ['/start', 'checks.urlStart'],
            ['/fail', 'checks.urlFail'],
            ['/<code>', 'checks.urlCode'],
          ] as const
        ).map(([suffix, label]) => (
          <div key={label} className="flex min-w-0 gap-2">
            <dt className="shrink-0 font-mono text-fg-2" translate="no">
              {suffix || '/'}
            </dt>
            <dd className="min-w-0 text-fg-3">{t(label)}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-3 text-13 text-fg-3">{t('checks.bodyHelp')}</p>

      <h3 className="mt-5 mb-2 text-xs font-medium text-fg-3">{t('checks.snippets')}</h3>
      <Segmented<SnippetKind>
        label={t('checks.snippets')}
        value={kind}
        onChange={setKind}
        size="sm"
        className="mb-2 flex w-full overflow-x-auto [&>button]:flex-1"
        options={SNIPPET_KINDS.map((value) => ({ value, label: t(`checks.snippet.${value}`) }))}
      />
      <CodeBox text={code[kind]} prompt={false} testId="ping-snippet" />
      <p className="mt-2 text-13 text-fg-3">{t(`checks.snippetHelp.${kind}`)}</p>

      {editing ? <CheckForm open check={job} onClose={() => setEditing(false)} onSaved={() => toast.show(t('checks.saved'), 'success')} /> : null}
      <ConfirmDialog
        open={confirm === 'rotate'}
        title={t('checks.rotateTitle')}
        body={t('checks.rotateBody')}
        confirmLabel={t('checks.rotate')}
        onConfirm={() => rotate.mutate()}
        onClose={() => setConfirm(null)}
        pending={rotate.isPending}
        error={rotate.isError ? errorMessage(rotate.error, t) : null}
      />
      <ConfirmDialog
        open={confirm === 'delete'}
        title={t('checks.deleteTitle', { name: job.label })}
        body={t('checks.deleteBody')}
        confirmLabel={t('common.delete')}
        danger
        onConfirm={() => remove.mutate()}
        onClose={() => setConfirm(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      >
        {needsApproval ? <Callout icon={UserCheck}>{t('approvals.required')}</Callout> : null}
      </ConfirmDialog>
    </Panel>
  )
}
