import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Tag, Trash2, UserPlus, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useTagOwners, useTeamMembers, useTeams, useUsers } from '../../lib/queries'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { useIsAdmin } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import { isValidTag, normalizeTag } from '../../lib/filters'
import type { Team, TeamMember, TeamRole } from '../../lib/types'
import { PageHeader } from '../../components/ui/PageHeader'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button, IconButton } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, FieldActions, Input, Select } from '../../components/ui/Form'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { useToast } from '../../components/ui/toast-context'
import { TagRunbooksPanel } from './TagRunbooksPanel'
import { ApprovalPanel } from './ApprovalPanel'
import { RetentionPanel } from './RetentionPanel'

const ROLES: TeamRole[] = ['viewer', 'editor', 'admin']
const NAME_MAX = 60
const EMAIL = /^[^\s@]+@[^\s@]+$/

/** Creates a team (team undefined) or renames one. */
function TeamDialog({ team, onClose }: { team?: Team; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [name, setName] = useState(team?.name ?? '')
  const [error, setError] = useState('')
  const save = useMutation({
    mutationFn: (value: string) => (team ? api.renameTeam(team.id, value) : api.createTeam(value)),
    onSuccess: (saved) => {
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      void queryClient.invalidateQueries({ queryKey: keys.session })
      toast.show(team ? t('teams.renamed', { name: saved.name }) : t('teams.created', { name: saved.name }), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const value = name.trim()
    if (!value || value.length > NAME_MAX) {
      setError(t('teams.nameInvalid', { max: NAME_MAX }))
      return
    }
    setError('')
    save.mutate(value)
  }
  return (
    <Dialog
      open
      onClose={onClose}
      size="sm"
      title={team ? t('teams.rename') : t('teams.newTitle')}
      description={team ? undefined : t('teams.newLead')}
      icon={<Users className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="team-form" variant="primary" loading={save.isPending}>
            {team ? t('common.save') : t('teams.create')}
          </Button>
        </>
      }
    >
      <form id="team-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('teams.name')} error={error}>
          <Input name="name" value={name} onChange={(event) => setName(event.target.value)} maxLength={NAME_MAX} autoComplete="off" />
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** The members of a team: its admins add, change and remove them. */
function MembersPanel({ team }: { team: Team }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const members = useTeamMembers(team.id)
  const canManage = team.my_role === 'admin'
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<TeamRole>('viewer')
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState<TeamMember | null>(null)
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: keys.teamMembers(team.id) })
    void queryClient.invalidateQueries({ queryKey: keys.teams })
    void queryClient.invalidateQueries({ queryKey: keys.users })
  }
  const put = useMutation({
    mutationFn: ({ email, role }: { email: string; role: TeamRole }) => api.setTeamMember(team.id, email, role),
    onSuccess: (member) => {
      refresh()
      setEmail('')
      toast.show(t('teams.memberSaved', { email: member.email, role: t(`teams.role.${member.role}`) }), 'success')
    },
    onError: (err) => toast.show(errorMessage(err, t), 'error'),
  })
  const remove = useMutation({
    mutationFn: (userId: number) => api.removeTeamMember(team.id, userId),
    onSuccess: () => {
      refresh()
      setRemoving(null)
      toast.show(t('teams.memberRemoved'), 'success')
    },
  })
  const add = (event: FormEvent) => {
    event.preventDefault()
    if (!EMAIL.test(email.trim())) {
      setError(t('users.invalidEmail'))
      return
    }
    setError('')
    put.mutate({ email: email.trim(), role })
  }
  return (
    <Panel
      id={`team-${team.id}`}
      title={t('teams.membersOf', { name: team.name })}
      description={t('teams.membersLead')}
      icon={<Users className="size-4" aria-hidden="true" />}
      bodyClassName="p-0 sm:p-0"
    >
      {members.isPending ? (
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={2} />
        </LoadingRegion>
      ) : members.isError ? (
        <ErrorState error={members.error} onRetry={() => members.refetch()} />
      ) : members.data.length === 0 ? (
        <EmptyState compact icon={Users} title={t('teams.noMembers')} className="px-4 py-3 sm:px-5" />
      ) : (
        <ul className="divide-y divide-border">
          {members.data.map((member) => (
            <li key={member.user_id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
              <span className="min-w-0 basis-full truncate font-medium text-fg sm:basis-0 sm:flex-1" translate="no">
                {member.email}
              </span>
              {canManage ? (
                <>
                  <Select
                    aria-label={t('teams.roleOf', { email: member.email })}
                    value={member.role}
                    onChange={(event) => put.mutate({ email: member.email, role: event.target.value as TeamRole })}
                    wrapperClassName="w-32"
                  >
                    {ROLES.map((r) => (
                      <option key={r} value={r}>
                        {t(`teams.role.${r}`)}
                      </option>
                    ))}
                  </Select>
                  <IconButton label={t('teams.removeMember', { email: member.email })} size="sm" onClick={() => setRemoving(member)}>
                    <Trash2 className="size-4" aria-hidden="true" />
                  </IconButton>
                </>
              ) : (
                <Badge tone={member.role === 'admin' ? 'accent' : 'neutral'}>{t(`teams.role.${member.role}`)}</Badge>
              )}
            </li>
          ))}
        </ul>
      )}
      {canManage ? (
        <form onSubmit={add} className="flex flex-wrap items-start gap-3 border-t border-border px-4 py-3.5 sm:px-5" noValidate>
          <Field label={t('teams.addMember')} help={t('teams.addMemberHelp')} error={error} className="min-w-56 flex-1">
            <Input name="email" type="email" value={email} onChange={(event) => setEmail(event.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label={t('users.role')} className="w-36">
            <Select name="role" value={role} onChange={(event) => setRole(event.target.value as TeamRole)}>
              {ROLES.map((r) => (
                <option key={r} value={r}>
                  {t(`teams.role.${r}`)}
                </option>
              ))}
            </Select>
          </Field>
          <FieldActions>
            <Button type="submit" icon={<UserPlus className="size-4" aria-hidden="true" />} loading={put.isPending}>
              {t('teams.add')}
            </Button>
          </FieldActions>
        </form>
      ) : null}
      <ConfirmDialog
        open={removing !== null}
        title={t('teams.removeMemberTitle', { email: removing?.email ?? '' })}
        body={t('teams.removeMemberBody', { name: team.name })}
        confirmLabel={t('users.remove')}
        onConfirm={() => removing && remove.mutate(removing.user_id)}
        onClose={() => setRemoving(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </Panel>
  )
}

/** The owners of tags: server admins set who answers for every job carrying a tag. */
function TagOwnersPanel({ teams }: { teams: Team[] }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const owners = useTagOwners()
  const users = useUsers(isAdmin)
  const [tag, setTag] = useState('')
  const [owner, setOwner] = useState('')
  const [error, setError] = useState('')
  const set = useMutation({
    mutationFn: ({ tag, owner }: { tag: string; owner: string }) => {
      const [kind, id] = owner.split(':')
      return api.setTagOwner(tag, kind === 'user' ? { user_id: Number(id), team_id: null } : kind === 'team' ? { team_id: Number(id), user_id: null } : null)
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.tagOwners })
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      setTag('')
      setOwner('')
      toast.show(t('owners.tagSaved'), 'success')
    },
    onError: (err) => toast.show(errorMessage(err, t), 'error'),
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    const value = normalizeTag(tag)
    if (!isValidTag(value) || !owner) {
      setError(t('channels.required'))
      return
    }
    setError('')
    set.mutate({ tag: value, owner })
  }
  const list = owners.data ?? []
  if (!isAdmin && list.length === 0) return null
  return (
    <Panel id="tag-owners" title={t('owners.tagsTitle')} description={t('owners.tagsLead')} icon={<Tag className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
      {list.length === 0 ? (
        <EmptyState compact icon={Tag} title={t('owners.noTags')} className="px-4 py-3 sm:px-5" />
      ) : (
        <ul className="divide-y divide-border">
          {list.map((o) => (
            <li key={o.tag} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 sm:px-5">
              <Badge tone="neutral" icon={Tag}>
                {o.tag}
              </Badge>
              <span className="min-w-0 flex-1 truncate text-sm text-fg" translate="no">
                {o.team_id ? t('owners.teamOwner', { team: o.team_name ?? '' }) : o.email}
              </span>
              {isAdmin ? (
                <IconButton label={t('owners.removeTag', { tag: o.tag })} size="sm" onClick={() => set.mutate({ tag: o.tag, owner: '' })}>
                  <Trash2 className="size-4" aria-hidden="true" />
                </IconButton>
              ) : null}
            </li>
          ))}
        </ul>
      )}
      {isAdmin ? (
        <form onSubmit={submit} className="flex flex-wrap items-end gap-3 border-t border-border px-4 py-3.5 sm:px-5" noValidate>
          <Field label={t('tags.tag')} error={error} className="w-40">
            <Input name="tag" value={tag} onChange={(event) => setTag(event.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label={t('owners.owner')} className="min-w-48 flex-1">
            <Select name="owner" value={owner} onChange={(event) => setOwner(event.target.value)}>
              <option value="">{t('escalation.pick')}</option>
              {teams.map((team) => (
                <option key={`team:${team.id}`} value={`team:${team.id}`}>
                  {t('owners.teamOwner', { team: team.name })}
                </option>
              ))}
              {(users.data ?? []).map((u) => (
                <option key={`user:${u.id}`} value={`user:${u.id}`}>
                  {u.email}
                </option>
              ))}
            </Select>
          </Field>
          <Button type="submit" loading={set.isPending}>
            {t('owners.setTag')}
          </Button>
        </form>
      ) : null}
    </Panel>
  )
}

/** Teams: who sees and changes which hosts and jobs. */
export function TeamsPage() {
  const { t, tn } = useI18n()
  useDocumentTitle(t('teams.title'))
  const isAdmin = useIsAdmin()
  const teams = useTeams()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<{ team?: Team; key: number } | null>(null)
  const [deleting, setDeleting] = useState<Team | null>(null)
  const [selected, setSelected] = useState<number | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteTeam(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      void queryClient.invalidateQueries({ queryKey: keys.session })
      setDeleting(null)
      toast.show(t('teams.deleted'), 'success')
    },
  })
  const list = teams.data ?? []
  const current = list.find((team) => team.id === selected) ?? list[0]
  return (
    <>
      <PageHeader
        title={t('teams.title')}
        lead={t('teams.lead')}
        actions={
          isAdmin ? (
            <Button variant="primary" onClick={() => setEditing({ key: Date.now() })} icon={<Plus className="size-4" aria-hidden="true" />}>
              {t('teams.new')}
            </Button>
          ) : undefined
        }
      />
      <div className="space-y-5">
        <Panel id="teams" title={t('teams.title')} icon={<Users className="size-4" aria-hidden="true" />} bodyClassName="p-0 sm:p-0">
          {teams.isPending ? (
            <LoadingRegion label={t('common.loading')}>
              <SkeletonRows rows={2} />
            </LoadingRegion>
          ) : teams.isError ? (
            <ErrorState error={teams.error} onRetry={() => teams.refetch()} />
          ) : list.length === 0 ? (
            <EmptyState icon={Users} title={t('teams.emptyTitle')} body={t('teams.emptyBody')} />
          ) : (
            <ul className="divide-y divide-border">
              {list.map((team) => (
                <li key={team.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3.5 sm:px-5">
                  <button
                    type="button"
                    onClick={() => setSelected(team.id)}
                    aria-pressed={current?.id === team.id}
                    className="min-w-0 flex-1 rounded-md text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
                  >
                    <span className="block truncate font-medium text-fg" translate="no">
                      {team.name}
                    </span>
                    <span className="mt-0.5 block text-13 text-fg-3">
                      {tn('teams.memberCount', team.members)} · {tn('hosts.count', team.hosts)} · {tn('teams.jobCount', team.jobs)}
                    </span>
                  </button>
                  <Badge tone={team.my_role === 'admin' ? 'accent' : 'neutral'}>{t(`teams.role.${team.my_role}`)}</Badge>
                  {isAdmin || team.my_role === 'admin' ? (
                    <div className="flex items-center" role="group" aria-label={t('teams.actions', { name: team.name })}>
                      <IconButton label={t('teams.renameNamed', { name: team.name })} size="sm" onClick={() => setEditing({ team, key: Date.now() })}>
                        <Pencil className="size-4" aria-hidden="true" />
                      </IconButton>
                      {isAdmin && team.id !== 1 ? (
                        <IconButton
                          label={t('teams.deleteNamed', { name: team.name })}
                          size="sm"
                          onClick={() => {
                            remove.reset()
                            setDeleting(team)
                          }}
                        >
                          <Trash2 className="size-4" aria-hidden="true" />
                        </IconButton>
                      ) : null}
                    </div>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </Panel>
        {current ? <MembersPanel key={current.id} team={current} /> : null}
        {current ? <ApprovalPanel key={`approval-${current.id}`} team={current} /> : null}
        {current ? <RetentionPanel key={`retention-${current.id}`} team={current} /> : null}
        <TagOwnersPanel teams={list} />
        <TagRunbooksPanel />
        <Callout>{t('teams.rolesNote')}</Callout>
      </div>
      {editing ? <TeamDialog key={editing.key} team={editing.team} onClose={() => setEditing(null)} /> : null}
      <ConfirmDialog
        open={deleting !== null}
        title={t('teams.deleteTitle', { name: deleting?.name ?? '' })}
        body={t('teams.deleteBody')}
        confirmLabel={t('teams.delete')}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
        onClose={() => setDeleting(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </>
  )
}
