import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { CircleAlert, CircleCheck, Clock, ExternalLink, KeyRound, Pencil, PlugZap, Plus, Trash2, TriangleAlert, UserCheck, type LucideIcon } from 'lucide-react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { errorMessage } from '../../lib/errors'
import { isHeld, useApprovalRequested, useRequiresApproval } from '../../lib/approvals'
import { useTeamsWith } from '../../lib/session'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { githubApi, githubKeys, isGitHubOff, useGitHubRepos, type GitHubRepo, type GitHubRepoStatus } from '../../lib/github'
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
import { GitHubMark } from '../../components/ui/GitHubMark'
import type { Tone } from '../../components/ui/status'
import { GitHubRepoForm } from './GitHubRepoForm'

const STATUS: Record<GitHubRepoStatus, { tone: Tone; icon: LucideIcon }> = {
  new: { tone: 'neutral', icon: Clock },
  ok: { tone: 'success', icon: CircleCheck },
  error: { tone: 'danger', icon: CircleAlert },
}

/** Why GitHub repositories are unavailable: the server has no CRONCROW_SECRET_KEY. */
function GitHubOffNotice() {
  const { t } = useI18n()
  return (
    <Callout tone="warning" icon={KeyRound} role="status">
      <p className="font-medium">{t('github.offTitle')}</p>
      <p className="mt-1 text-fg-2">{t('github.offBody')}</p>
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

function RepoRow({ repo, manage, onEdit, onDelete }: { repo: GitHubRepo; manage: boolean; onEdit: () => void; onDelete: () => void }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const queryClient = useQueryClient()
  const test = useMutation({
    mutationFn: () => githubApi.test(repo.id),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: githubKeys.all }),
  })
  const status = STATUS[repo.status]
  return (
    <li className="space-y-3 px-4 py-4 sm:px-5" data-testid={`github-repo-${repo.id}`}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-surface-2 text-fg-2">
            <GitHubMark className="size-4" aria-hidden="true" />
          </span>
          <div className="min-w-0">
            <a
              href={repo.html_url}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex max-w-full items-center gap-1 truncate font-medium text-fg hover:underline"
              translate="no"
            >
              {repo.full_name}
              <ExternalLink className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
              <span className="sr-only">{t('github.opensNewTab')}</span>
            </a>
            <p className="mt-0.5 text-xs text-fg-3">
              <Link to="/jobs?type=github" className="hover:text-fg hover:underline">
                {tn('github.jobs', repo.jobs)}
              </Link>
              {' · '}
              <span translate="no">{repo.token_hint}</span>
            </p>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={status.tone} icon={status.icon}>
            {t(`github.status.${repo.status}`)}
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
        <Item label={t('github.lastPoll')}>{repo.last_poll_at ? <RelativeTime value={repo.last_poll_at} /> : t('github.never')}</Item>
        <Item label={t('github.nextPoll')}>{repo.next_poll_at ? <RelativeTime value={repo.next_poll_at} /> : t('github.soon')}</Item>
        <Item label={t('github.interval')}>{repo.interval_seconds % 60 === 0 ? f.minutes(repo.interval_seconds / 60) : f.duration(repo.interval_seconds * 1000)}</Item>
        <Item label={t('github.rateLimit')}>
          {repo.rate_limit_remaining === null ? '—' : tn('github.rateLeft', repo.rate_limit_remaining)}
        </Item>
      </dl>
      {test.data ? (
        test.data.ok ? (
          <Callout icon={CircleCheck} role="status">
            {t('github.testOk')}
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
      {repo.last_error ? (
        <Callout tone="danger" icon={CircleAlert}>
          <span className="break-words">{repo.last_error}</span>
          {repo.failures > 1 ? <span className="mt-1 block text-xs text-fg-3">{tn('github.failures', repo.failures)}</span> : null}
        </Callout>
      ) : repo.last_warning ? (
        <Callout tone="warning" icon={TriangleAlert}>
          <span className="break-words">{repo.last_warning}</span>
        </Callout>
      ) : null}
    </li>
  )
}

/** The GitHub repositories whose scheduled workflows are monitored. */
export function GitHubPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('github.title'))
  const repos = useGitHubRepos()
  const adminTeams = useTeamsWith('admin')
  const queryClient = useQueryClient()
  const [adding, setAdding] = useState(0)
  const [editing, setEditing] = useState<GitHubRepo | null>(null)
  const [deleting, setDeleting] = useState<GitHubRepo | null>(null)
  const approvalRequested = useApprovalRequested()
  const needsApproval = useRequiresApproval(deleting?.team_id)
  const remove = useMutation({
    mutationFn: (id: number) => githubApi.remove(id),
    onSuccess: (answer) => {
      setDeleting(null)
      if (isHeld(answer)) {
        approvalRequested()
        return
      }
      void queryClient.invalidateQueries({ queryKey: githubKeys.all })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
    },
  })
  const manages = (repo: GitHubRepo) => adminTeams.some((team) => team.id === repo.team_id)
  const off = isGitHubOff(repos.error)
  const button =
    adminTeams.length && !off ? (
      <Button variant="primary" onClick={() => setAdding(Date.now())} icon={<Plus className="size-4" aria-hidden="true" />}>
        {t('github.add')}
      </Button>
    ) : undefined
  const list = repos.data?.items ?? []
  const icon = <GitHubMark className="size-4" aria-hidden="true" />

  return (
    <>
      <PageHeader title={t('github.title')} lead={t('github.lead')} actions={list.length ? button : undefined} />
      <Panel id="github-repos" title={t('github.repositories')} icon={icon} bodyClassName="p-0 sm:p-0">
        {repos.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : off ? (
          <div className="p-4 sm:p-5">
            <GitHubOffNotice />
          </div>
        ) : repos.isError ? (
          <ErrorState error={repos.error} onRetry={() => repos.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState icon={GitHubMark} title={t('github.emptyTitle')} body={t('github.emptyBody')} action={button} />
        ) : (
          <ul className="divide-y divide-border">
            {list.map((repo) => (
              <RepoRow key={repo.id} repo={repo} manage={manages(repo)} onEdit={() => setEditing(repo)} onDelete={() => setDeleting(repo)} />
            ))}
          </ul>
        )}
      </Panel>
      {adding ? <GitHubRepoForm key={adding} open onClose={() => setAdding(0)} /> : null}
      {editing ? <GitHubRepoForm key={editing.id} open repo={editing} onClose={() => setEditing(null)} /> : null}
      {deleting ? (
        <ConfirmDialog
          open
          title={t('github.deleteTitle', { name: deleting.full_name })}
          body={tn('github.deleteBody', deleting.jobs)}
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
