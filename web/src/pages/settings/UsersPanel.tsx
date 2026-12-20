import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { BookUser, KeyRound, Link2, Link2Off, MoreHorizontal, Network, ShieldCheck, ShieldOff, Smartphone, Trash2, UserCheck, UserPlus, UserRound, UserX, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useTeams, useUsers } from '../../lib/queries'
import { MIN_PASSWORD } from '../../lib/limits'
import { useAuthMethods } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { Role, TeamRoleInput, User } from '../../lib/types'
import { TeamRolesEditor } from '../../components/teams/TeamRolesEditor'
import { Panel } from '../../components/ui/Card'
import { Badge } from '../../components/ui/Badge'
import { Button, IconButton } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Field, Input, Segmented } from '../../components/ui/Form'
import { Menu, MenuItem, MenuSeparator } from '../../components/ui/Menu'
import { Callout, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

const EMAIL = /^[^\s@]+@[^\s@]+$/

function RolePicker({ value, onChange }: { value: Role; onChange: (role: Role) => void }) {
  const { t } = useI18n()
  return (
    <Segmented
      label={t('users.role')}
      value={value}
      onChange={onChange}
      options={[
        { value: 'member', label: t('users.role.member'), icon: UserRound },
        { value: 'admin', label: t('users.role.admin'), icon: ShieldCheck },
      ]}
      className="w-full [&>button]:flex-1"
    />
  )
}

function AddUserDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [role, setRole] = useState<Role>('member')
  const teams = useTeams()
  const [memberships, setMemberships] = useState<TeamRoleInput[]>([{ team_id: 1, role: 'viewer' }])
  const [errors, setErrors] = useState<Record<string, string>>({})
  // With single sign-on or LDAP, an account may have no password.
  const authMethods = useAuthMethods().data
  const passwordOptional = (authMethods?.sso || authMethods?.ldap) ?? false
  const create = useMutation({
    mutationFn: api.createUser,
    onSuccess: (user) => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t('users.added', { email: user.email }), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const email = String(form.get('email')).trim()
    const password = String(form.get('password'))
    const confirm = String(form.get('confirm'))
    const found: Record<string, string> = {}
    if (!EMAIL.test(email)) found.email = t('users.invalidEmail')
    if (password === '' && passwordOptional) {
      if (confirm !== '') found.confirm = t('setup.mismatch')
    } else if (password.length < MIN_PASSWORD) found.password = t('setup.tooShort')
    else if (password !== confirm) found.confirm = t('setup.mismatch')
    setErrors(found)
    const first = Object.keys(found)[0]
    if (first) {
      event.currentTarget.querySelector<HTMLInputElement>(`[name=${first}]`)?.focus()
      return
    }
    const teamsBody = role === 'member' ? { teams: memberships } : {}
    create.mutate(password === '' ? { email, role, ...teamsBody } : { email, role, password, ...teamsBody })
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t('users.add')}
      description={t('users.addLead')}
      icon={<UserPlus className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="user-form" variant="primary" loading={create.isPending}>
            {t('users.add')}
          </Button>
        </>
      }
    >
      <form id="user-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('settings.email')} error={errors.email}>
          <Input name="email" type="email" autoComplete="off" spellCheck={false} autoCapitalize="none" required />
        </Field>
        <Field label={t('users.role')} help={role === 'admin' ? t('users.role.adminHelp') : t('users.role.memberHelp')}>
          <RolePicker value={role} onChange={setRole} />
        </Field>
        {role === 'member' && teams.data ? <TeamRolesEditor teams={teams.data} value={memberships} onChange={setMemberships} /> : null}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('users.password')} help={passwordOptional ? (authMethods?.sso ? t('users.passwordOptionalHelp') : t('ldap.passwordOptionalHelp', { name: authMethods?.ldap_name || 'LDAP' })) : t('users.passwordHelp')} error={errors.password}>
            <Input name="password" type="password" autoComplete="new-password" required={!passwordOptional} />
          </Field>
          <Field label={t('users.confirmPassword')} error={errors.confirm}>
            <Input name="confirm" type="password" autoComplete="new-password" required={!passwordOptional} />
          </Field>
        </div>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

function ResetPasswordDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [errors, setErrors] = useState<Record<string, string>>({})
  const reset = useMutation({
    mutationFn: (password: string) => api.updateUser(user.id, { password }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t('users.passwordReset', { email: user.email }), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const password = String(form.get('password'))
    const found: Record<string, string> = {}
    if (password.length < MIN_PASSWORD) found.password = t('setup.tooShort')
    else if (password !== String(form.get('confirm'))) found.confirm = t('setup.mismatch')
    setErrors(found)
    if (Object.keys(found).length === 0) reset.mutate(password)
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('users.resetTitle', { email: user.email })}
      description={t('users.resetLead')}
      icon={<KeyRound className="size-5" aria-hidden="true" />}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="reset-form" variant="primary" loading={reset.isPending}>
            {t('users.reset')}
          </Button>
        </>
      }
    >
      <form id="reset-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('settings.newPassword')} error={errors.password}>
          <Input name="password" type="password" autoComplete="new-password" required />
        </Field>
        <Field label={t('settings.confirmPassword')} error={errors.confirm}>
          <Input name="confirm" type="password" autoComplete="new-password" required />
        </Field>
        {reset.isError ? <InlineError>{errorMessage(reset.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** A member's teams and roles, as a server admin sets them. */
function TeamsDialog({ user, onClose }: { user: User; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const teams = useTeams()
  const [memberships, setMemberships] = useState<TeamRoleInput[]>(() => (user.teams ?? []).map((m) => ({ team_id: m.team_id, role: m.role })))
  const save = useMutation({
    mutationFn: () => api.updateUser(user.id, { teams: memberships }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      void queryClient.invalidateQueries({ queryKey: keys.teams })
      toast.show(t('teams.membershipsSaved', { email: user.email }), 'success')
      onClose()
    },
  })
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('teams.membershipsOf', { email: user.email })}
      icon={<Users className="size-5" aria-hidden="true" />}
      size="sm"
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button variant="primary" onClick={() => save.mutate()} loading={save.isPending}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      {teams.data ? <TeamRolesEditor teams={teams.data} value={memberships} onChange={setMemberships} /> : null}
      {memberships.length === 0 ? <Callout className="mt-3">{t('teams.noTeamsNote')}</Callout> : null}
      {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
    </Dialog>
  )
}

function UserRow({ user, onReset, onRemove }: { user: User; onReset: () => void; onRemove: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const setRole = useMutation({
    mutationFn: (role: Role) => api.updateUser(user.id, { role }),
    onSuccess: (updated) => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t('users.roleChanged', { email: updated.email, role: t(`users.role.${updated.role}`) }), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const methods = useAuthMethods().data
  const sso = methods?.sso ?? false
  const ldap = methods?.ldap ?? false
  const ldapName = methods?.ldap_name || 'LDAP'
  const setLdapLink = useMutation({
    mutationFn: (allow: boolean) => api.updateUser(user.id, { ldap_link: allow }),
    onSuccess: (updated) => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t(updated.ldap_link_allowed ? 'ldap.linkAllowedDone' : 'ldap.adminUnlinked', { email: updated.email, name: ldapName }), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const setLink = useMutation({
    mutationFn: (allow: boolean) => api.updateUser(user.id, { sso_link: allow }),
    onSuccess: (updated) => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t(updated.sso_link_allowed ? 'users.ssoLinkAllowedDone' : 'users.ssoUnlinked', { email: updated.email }), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const setDisabled = useMutation({
    mutationFn: (disabled: boolean) => api.updateUser(user.id, { disabled }),
    onSuccess: (updated) => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t(updated.disabled ? 'scim.userDisabledDone' : 'scim.userEnabledDone', { email: updated.email }), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const [resetting, setResetting] = useState(false)
  const [editingTeams, setEditingTeams] = useState(false)
  const resetTwoFactor = useMutation({
    mutationFn: () => api.resetUserTwoFactor(user.id),
    onSuccess: () => {
      setResetting(false)
      void queryClient.invalidateQueries({ queryKey: keys.users })
      toast.show(t('users.twoFactorResetDone', { email: user.email }), 'success')
    },
  })
  const locked = user.owner || user.self
  const other: Role = user.role === 'admin' ? 'member' : 'admin'
  return (
    <li className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3.5 sm:px-5">
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="truncate font-medium text-fg" translate="no">
            {user.email}
          </span>
          {user.self ? <span className="text-xs text-fg-3">{t('users.you')}</span> : null}
        </p>
        <p className="mt-0.5 text-13 text-fg-3">
          {user.last_login_at ? (
            <>
              {t('users.lastLogin')} <RelativeTime value={user.last_login_at} />
            </>
          ) : (
            t('users.neverLoggedIn')
          )}
          {!user.has_password ? <> · {user.ldap_linked && !user.sso_linked ? t('ldap.usersOnly', { name: ldapName }) : t('users.ssoOnly')}</> : null}
          {sso && user.sso_linked ? <> · {t('users.ssoLinked')}</> : null}
          {sso && !user.sso_linked && user.sso_link_allowed ? <> · {t('users.ssoLinkPending')}</> : null}
          {ldap && !user.ldap_linked && user.ldap_link_allowed ? <> · {t('ldap.usersLinkPending', { name: ldapName })}</> : null}
        </p>
        {user.ldap_linked ? (
          <p className="mt-0.5 flex min-w-0 items-center gap-1.5 text-13 text-fg-3" title={user.ldap_dn}>
            <BookUser className="size-3.5 shrink-0" aria-hidden="true" />
            <span className="truncate">
              {t('ldap.usersLinked', { name: ldapName })}
              {user.ldap_name ? (
                <>
                  {' · '}
                  <span translate="no">{user.ldap_name}</span>
                </>
              ) : null}
            </span>
          </p>
        ) : null}
        {user.role !== 'admin' && user.teams?.length ? (
          <p className="mt-1 flex flex-wrap gap-1.5">
            {user.teams.map((m) => (
              <Badge key={m.team_id} tone="neutral">
                <span translate="no">{m.team_name}</span>: {t(`teams.role.${m.role}`)}
              </Badge>
            ))}
          </p>
        ) : null}
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {user.two_factor ? (
          <Badge tone="neutral" icon={Smartphone}>
            {t('users.twoFactor')}
          </Badge>
        ) : null}
        {user.disabled ? (
          <Badge tone="danger" icon={UserX}>
            {user.disabled_by === 'scim' ? t('scim.disabledByScim') : t('scim.disabledByAdmin')}
          </Badge>
        ) : null}
        {user.scim ? (
          <Badge tone="neutral" icon={Network}>
            {t('scim.badge')}
          </Badge>
        ) : null}
        {user.owner ? <Badge tone="neutral">{t('users.owner')}</Badge> : null}
        <Badge tone={user.role === 'admin' ? 'accent' : 'neutral'} icon={user.role === 'admin' ? ShieldCheck : UserRound}>
          {t(`users.role.${user.role}`)}
        </Badge>
        {locked ? (
          <span className="size-8" aria-hidden="true" />
        ) : (
          <Menu
            label={t('users.actions', { email: user.email })}
            trigger={(props) => (
              <IconButton {...props} label={t('users.actions', { email: user.email })} size="sm">
                <MoreHorizontal className="size-4" aria-hidden="true" />
              </IconButton>
            )}
          >
            <MenuItem
              onSelect={() => setRole.mutate(other)}
              icon={other === 'admin' ? <ShieldCheck className="size-4 text-fg-3" aria-hidden="true" /> : <UserRound className="size-4 text-fg-3" aria-hidden="true" />}
            >
              {other === 'admin' ? t('users.makeAdmin') : t('users.makeMember')}
            </MenuItem>
            {user.role !== 'admin' ? (
              <MenuItem onSelect={() => setEditingTeams(true)} icon={<Users className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('teams.editMemberships')}
              </MenuItem>
            ) : null}
            <MenuItem onSelect={onReset} icon={<KeyRound className="size-4 text-fg-3" aria-hidden="true" />}>
              {t('users.reset')}
            </MenuItem>
            {user.two_factor ? (
              <MenuItem onSelect={() => setResetting(true)} icon={<ShieldOff className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('users.twoFactorReset')}
              </MenuItem>
            ) : null}
            {sso && !user.sso_linked && !user.sso_link_allowed ? (
              <MenuItem onSelect={() => setLink.mutate(true)} icon={<Link2 className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('users.ssoAllowLink')}
              </MenuItem>
            ) : null}
            {sso && (user.sso_linked || user.sso_link_allowed) && user.has_password ? (
              <MenuItem onSelect={() => setLink.mutate(false)} icon={<Link2Off className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('users.ssoUnlink')}
              </MenuItem>
            ) : null}
            {ldap && !user.ldap_linked && !user.ldap_link_allowed ? (
              <MenuItem onSelect={() => setLdapLink.mutate(true)} icon={<Link2 className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('ldap.allowLink', { name: ldapName })}
              </MenuItem>
            ) : null}
            {ldap && (user.ldap_linked || user.ldap_link_allowed) && user.has_password ? (
              <MenuItem onSelect={() => setLdapLink.mutate(false)} icon={<Link2Off className="size-4 text-fg-3" aria-hidden="true" />}>
                {t('ldap.adminUnlink', { name: ldapName })}
              </MenuItem>
            ) : null}
            <MenuItem
              onSelect={() => setDisabled.mutate(!user.disabled)}
              icon={user.disabled ? <UserCheck className="size-4 text-fg-3" aria-hidden="true" /> : <UserX className="size-4 text-fg-3" aria-hidden="true" />}
            >
              {user.disabled ? t('scim.enableUser') : t('scim.disableUser')}
            </MenuItem>
            <MenuSeparator />
            <MenuItem onSelect={onRemove} icon={<Trash2 className="size-4" aria-hidden="true" />} className="text-danger">
              {t('users.remove')}
            </MenuItem>
          </Menu>
        )}
      </div>
      <ConfirmDialog
        open={resetting}
        title={t('users.twoFactorResetTitle', { email: user.email })}
        body={t('users.twoFactorResetBody')}
        confirmLabel={t('users.twoFactorReset')}
        onConfirm={() => resetTwoFactor.mutate()}
        onClose={() => {
          setResetting(false)
          resetTwoFactor.reset()
        }}
        pending={resetTwoFactor.isPending}
        error={resetTwoFactor.isError ? errorMessage(resetTwoFactor.error, t) : null}
        danger
      />
      {editingTeams ? <TeamsDialog user={user} onClose={() => setEditingTeams(false)} /> : null}
    </li>
  )
}

/** Accounts of the interface: admins add, promote, reset and remove them. */
export function UsersPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const users = useUsers()
  const [adding, setAdding] = useState(0)
  const [resetting, setResetting] = useState<User | null>(null)
  const [removing, setRemoving] = useState<User | null>(null)
  const remove = useMutation({
    mutationFn: (id: number) => api.deleteUser(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.users })
      setRemoving(null)
      toast.show(t('users.removed'), 'success')
    },
  })
  return (
    <div className="space-y-5">
      <Panel
        id="users"
        title={t('users.title')}
        description={t('users.lead')}
        icon={<Users className="size-4" aria-hidden="true" />}
        actions={
          <Button size="sm" variant="primary" onClick={() => setAdding(Date.now())} icon={<UserPlus className="size-4" aria-hidden="true" />}>
            {t('users.add')}
          </Button>
        }
        bodyClassName="p-0 sm:p-0"
      >
        {users.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : users.isError ? (
          <ErrorState error={users.error} onRetry={() => users.refetch()} />
        ) : (
          <ul className="divide-y divide-border">
            {users.data.map((user) => (
              <UserRow
                key={user.id}
                user={user}
                onReset={() => setResetting(user)}
                onRemove={() => {
                  remove.reset()
                  setRemoving(user)
                }}
              />
            ))}
          </ul>
        )}
      </Panel>
      <Callout>{t('users.roles')}</Callout>
      {adding ? <AddUserDialog key={adding} open onClose={() => setAdding(0)} /> : null}
      {resetting ? <ResetPasswordDialog user={resetting} onClose={() => setResetting(null)} /> : null}
      <ConfirmDialog
        open={removing !== null}
        title={t('users.removeTitle', { email: removing?.email ?? '' })}
        body={t('users.removeBody')}
        confirmLabel={t('users.remove')}
        danger
        onConfirm={() => removing && remove.mutate(removing.id)}
        onClose={() => setRemoving(null)}
        pending={remove.isPending}
        error={remove.isError ? errorMessage(remove.error, t) : null}
      />
    </div>
  )
}
