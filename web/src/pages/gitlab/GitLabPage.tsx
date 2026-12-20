import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { CircleAlert, CircleCheck, Clock, ExternalLink, KeyRound, Pencil, PlugZap, Plus, Trash2, TriangleAlert, UserCheck, type LucideIcon } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'
import { useTeamsWith } from '../../lib/session'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { gitlabApi, gitlabKeys, isGitLabOff, useGitLabProjects, type GitLabProject, type GitLabProjectStatus } from '../../lib/gitlab'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button } from '../../components/ui/Button'
import { Callout, EmptyState, ErrorState } from '../../components/ui/States'
import { CodeBox } from '../../components/ui/CodeBox'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { GitLabMark } from '../../components/ui/GitLabMark'
import type { Tone } from '../../components/ui/status'
import { GitLabProjectForm } from './GitLabProjectForm'

const STATUS: Record<GitLabProjectStatus, { tone: Tone; icon: LucideIcon }> = {
  new: { tone: 'neutral', icon: Clock },
  ok: { tone: 'success', icon: CircleCheck },
  error: { tone: 'danger', icon: CircleAlert },
}

/** Why GitLab projects are unavailable: the server has no CRONCROW_SECRET_KEY. */
function GitLabOffNotice() {
  const { t } = useI18n()
  return (
    <Callout tone="warning" icon={KeyRound} role="status">
      <p className="font-medium">{t('gitlab.offTitle')}</p>
      <p className="mt-1 text-fg-2">{t('gitlab.offBody')}</p>
      <div className="mt-2.5">
        <CodeBox text="openssl rand -base64 32" />
      </div>
    </Callout>
  )
}

function Item({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-fg-3">{label}</dt>
      <dd className="mt-0.5 truncate text-13 text-fg-2">{children}</dd>
    </div>
  )
}

function ProjectRow({ project, manage, onEdit, onDelete }: { project: GitLabProject; manage: boolean; onEdit: () => void; onDelete: () => void }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const queryClient = useQueryClient()
  const test = useMutation({
    mutationFn: () => gitlabApi.test(project.id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: gitlabKeys.all }),
  })
  const status = STATUS[project.status]
  return (
    <li className="space-y-3 px-4 py-4 sm:px-5" data-testid={`gitlab-project-${project.id}`}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-2 text-fg-2">
            <GitLabMark className="size-4" aria-hidden="true" />
          </span>
          <div className="min-w-0">
            <a
              href={project.web_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex max-w-full items-center gap-1 truncate font-medium text-fg hover:underline"
              translate="no"
            >
              {project.name}
              <ExternalLink className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
              <span className="sr-only">{t('gitlab.opensNewTab')}</span>
            </a>
            <p className="mt-0.5 text-xs text-fg-3">
              <Link to="/jobs?type=gitlab" className="hover:text-fg hover:underline">
                {tn('gitlab.jobs', project.jobs)}
              </Link>
              {' · '}
              <span translate="no">{project.token_hint}</span>
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={status.tone} icon={status.icon}>
            {t(`github.status.${project.status}`)}
          </Badge>
          {manage ? (
            <>
              <Button size="sm" icon={<PlugZap className="size-4" aria-hidden="true" />} loading={test.isPending} onClick={() => test.mutate()}>
                {t('github.test')}
              </Button>
              <Button size="sm" icon={<Pencil className="size-4" aria-hidden="true" />} onClick={onEdit}>
                {t('common.edit')}
              </Button>
              <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" aria-hidden="true" />} onClick={onDelete}>
                {t('common.delete')}
              </Button>
            </>
          ) : null}
        </div>
      </div>
      <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Item label={t('github.lastPoll')}>{project.last_poll_at ? <RelativeTime value={project.last_poll_at} /> : t('github.never')}</Item>
        <Item label={t('github.nextPoll')}>{project.next_poll_at ? <RelativeTime value={project.next_poll_at} /> : t('github.soon')}</Item>
        <Item label={t('github.interval')}>{project.interval_seconds % 60 === 0 ? f.minutes(project.interval_seconds / 60) : f.duration(project.interval_seconds * 1000)}</Item>
        <Item label={t('gitlab.rateLimit')}>
          {project.rate_limit_remaining === null ? '—' : tn('gitlab.rateLeft', project.rate_limit_remaining)}
        </Item>
      </dl>
      {test.data ? (
        test.data.ok ? (
          <Callout icon={CircleCheck} role="status">
            {t('gitlab.testOk')}
          </Callout>
        ) : (
          <Callout tone="danger" role="alert">
            {t('github.testFailed', { error: test.data.error ?? '' })}
          </Callout>
        )
      ) : test.isError ? (
        <Callout tone="danger" role="alert">
          {errorMessage(test.error, t)}
        </Callout>
      ) : null}
      {project.last_error ? (
        <Callout tone="danger" icon={CircleAlert}>
          <span className="break-words">{project.last_error}</span>
          {project.failures > 1 ? <span className="mt-1 block text-xs text-fg-3">{tn('github.failures', project.failures)}</span> : null}
        </Callout>
      ) : project.last_warning ? (
        <Callout tone="warning" icon={TriangleAlert}>
          <span className="break-words">{project.last_warning}</span>
        </Callout>
      ) : null}
    </li>
  )
}

/** The GitLab projects whose pipeline schedules are monitored. */
export function GitLabPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('gitlab.title'))
  const projects = useGitLabProjects()
  const adminTeams = useTeamsWith('admin')
  const queryClient = useQueryClient()
  const [adding, setAdding] = useState(0)
  const [editing, setEditing] = useState<GitLabProject | null>(null)
  const [deleting, setDeleting] = useState<GitLabProject | null>(null)
  const approvalRequested = useApprovalRequested()
  const needsApproval = useRequiresApproval(deleting?.team_id)
  const remove = useMutation({
    mutationFn: (id: number) => gitlabApi.remove(id),
    onSuccess: (answer) => {
      setDeleting(null)
      if (isHeld(answer)) {
        approvalRequested()
        return
      }
      void queryClient.invalidateQueries({ queryKey: gitlabKeys.all })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
    },
  })
  const manages = (project: GitLabProject) => adminTeams.some((team) => team.id === project.team_id)
  const off = isGitLabOff(projects.error)
  const button =
    adminTeams.length && !off ? (
      <Button variant="primary" onClick={() => setAdding(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
        {t('gitlab.add')}
      </Button>
    ) : undefined
  const list = projects.data?.items ?? []
  const icon = <GitLabMark className="size-4" aria-hidden="true" />

  return (
    <>
      <PageHeader title={t('gitlab.title')} lead={t('gitlab.lead')} actions={list.length ? button : undefined} />
      <Panel id="gitlab-projects" title={t('gitlab.projects')} icon={icon} bodyClassName="p-0 sm:p-0">
        {projects.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : off ? (
          <div className="p-4 sm:p-5">
            <GitLabOffNotice />
          </div>
        ) : projects.isError ? (
          <ErrorState error={projects.error} onRetry={() => projects.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState icon={GitLabMark} title={t('gitlab.emptyTitle')} body={t('gitlab.emptyBody')} action={button} />
        ) : (
          <ul className="divide-y divide-border">
            {list.map((project) => (
              <ProjectRow key={project.id} project={project} manage={manages(project)} onEdit={() => setEditing(project)} onDelete={() => setDeleting(project)} />
            ))}
          </ul>
        )}
      </Panel>
      {adding ? <GitLabProjectForm key={adding} open onClose={() => setAdding(0)} /> : null}
      {editing ? <GitLabProjectForm key={editing.id} open project={editing} onClose={() => setEditing(null)} /> : null}
      {deleting ? (
        <ConfirmDialog
          open
          title={t('gitlab.deleteTitle', { name: deleting.name })}
          body={tn('gitlab.deleteBody', deleting.jobs)}
          confirmLabel={t('common.delete')}
          pending={remove.isPending}
          error={remove.isError ? errorMessage(remove.error, t) : null}
          onConfirm={() => remove.mutate(deleting.id)}
          onClose={() => setDeleting(null)}
        >
          {needsApproval ? <Callout icon={UserCheck}>{t('approvals.required')}</Callout> : null}
        </ConfirmDialog>
      ) : null}
    </>
  )
}
