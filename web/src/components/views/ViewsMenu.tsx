import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Bookmark, BookmarkPlus, ChevronDown, Settings2, Trash2, Users } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useSavedViews } from '../../lib/queries'
import { useSession, useTeamsWith } from '../../lib/session'
import { VIEW_NAME_MAX, sameFilters, viewFilters, viewHref } from '../../lib/views'
import { useI18n } from '../../i18n/useI18n'
import type { SavedView, SavedViewKind } from '../../lib/types'
import { Button, IconButton } from '../ui/Button'
import { Dialog } from '../ui/Dialog'
import { Field, Input, Select } from '../ui/Form'
import { Menu, MenuItem, MenuLabel, MenuSeparator } from '../ui/Menu'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'

/** The teams a view can be shared with: where the caller is at least editor. */
function ShareSelect({ value, onChange, id }: { value: number | null; onChange: (team: number | null) => void; id?: string }) {
  const { t } = useI18n()
  const teams = useTeamsWith('editor')
  return (
    <Select id={id} value={value ?? ''} onChange={(event) => onChange(event.target.value ? Number(event.target.value) : null)}>
      <option value="">{t('views.private')}</option>
      {teams.map((team) => (
        <option key={team.id} value={team.id}>
          {t('views.sharedWithTeam', { team: team.name })}
        </option>
      ))}
    </Select>
  )
}

function SaveViewDialog({ kind, filters, onClose }: { kind: SavedViewKind; filters: Record<string, string>; onClose: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [team, setTeam] = useState<number | null>(null)
  const tooLong = [...name.trim()].length > VIEW_NAME_MAX
  const save = useMutation({
    mutationFn: () => api.createView({ kind, name: name.trim(), filters, team_id: team }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.views })
      toast.show(t('views.saved'), 'success')
      onClose()
    },
  })
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (name.trim() && !tooLong) save.mutate()
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('views.saveTitle')}
      description={t('views.saveLead')}
      icon={<BookmarkPlus className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="save-view-form" variant="primary" loading={save.isPending} disabled={!name.trim() || tooLong}>
            {t('views.save')}
          </Button>
        </>
      }
    >
      <form id="save-view-form" onSubmit={submit} className="space-y-3">
        <Field label={t('views.name')} error={tooLong ? t('views.nameTooLong', { max: VIEW_NAME_MAX }) : undefined}>
          <Input value={name} onChange={(event) => setName(event.target.value)} autoComplete="off" required />
        </Field>
        <Field label={t('views.share')} help={t('views.shareHelp')}>
          <ShareSelect value={team} onChange={setTeam} />
        </Field>
        {save.isError ? <InlineError>{errorMessage(save.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** One view of the caller's in the manage dialog: rename, share, delete. */
function OwnView({ view }: { view: SavedView }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const [name, setName] = useState(view.name)
  const done = () => void queryClient.invalidateQueries({ queryKey: keys.views })
  const update = useMutation({
    mutationFn: (body: { name?: string; team_id?: number | null; unshare?: boolean }) => api.updateView(view.id, body),
    onSuccess: () => {
      done()
      toast.show(t('views.updated'), 'success')
    },
  })
  const remove = useMutation({
    mutationFn: () => api.deleteView(view.id),
    onSuccess: () => {
      done()
      toast.show(t('views.deleted'), 'success')
    },
  })
  const trimmed = name.trim()
  const rename = () => {
    if (trimmed && trimmed !== view.name && [...trimmed].length <= VIEW_NAME_MAX) update.mutate({ name: trimmed })
  }
  return (
    <li className="space-y-2 py-3">
      <div className="flex items-center gap-2">
        <Input
          aria-label={t('views.name')}
          value={name}
          onChange={(event) => setName(event.target.value)}
          onBlur={rename}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.preventDefault()
              rename()
            }
          }}
          className="flex-1"
        />
        <IconButton label={t('views.delete', { name: view.name })} onClick={() => remove.mutate()} disabled={remove.isPending}>
          <Trash2 className="size-4" aria-hidden="true" />
        </IconButton>
      </div>
      <ShareSelect value={view.team_id} onChange={(team) => update.mutate(team === null ? { unshare: true } : { team_id: team })} />
      {update.isError || remove.isError ? <InlineError>{errorMessage(update.error ?? remove.error, t)}</InlineError> : null}
    </li>
  )
}

function ManageViewsDialog({ views, onClose }: { views: SavedView[]; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('views.manageTitle')}
      description={t('views.manageLead')}
      icon={<Settings2 className="size-5" aria-hidden="true" />}
      footer={<Button onClick={onClose}>{t('common.close')}</Button>}
    >
      {views.length ? (
        <ul className="divide-y divide-border">
          {views.map((view) => (
            <OwnView key={view.id} view={view} />
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-3">{t('views.noneOwned')}</p>
      )}
    </Dialog>
  )
}

/** The saved views of a list: open one, save the current filters, manage one's own. */
export function ViewsMenu({ kind, params }: { kind: SavedViewKind; params: URLSearchParams }) {
  const { t } = useI18n()
  const navigate = useNavigate()
  const session = useSession().data
  const views = useSavedViews(kind)
  const [dialog, setDialog] = useState<'save' | 'manage' | null>(null)
  const current = viewFilters(params)
  const items = views.data ?? []
  const own = items.filter((view) => view.user_id === session?.id || session?.role === 'admin')
  const active = items.find((view) => sameFilters(view.filters, current))
  return (
    <>
      <Menu
        label={t('views.title')}
        trigger={(props) => (
          <Button {...props} size="sm" variant="ghost" icon={<Bookmark className="size-4" aria-hidden="true" />}>
            <span className="max-w-40 truncate">{active ? active.name : t('views.title')}</span>
            <ChevronDown className="size-3.5 text-fg-3" aria-hidden="true" />
          </Button>
        )}
      >
        {items.length ? (
          <>
            <MenuLabel>{t('views.title')}</MenuLabel>
            {items.map((view) => (
              <MenuItem
                key={view.id}
                onSelect={() => navigate(viewHref(view))}
                icon={view.team_id ? <Users className="size-4 text-fg-3" aria-hidden="true" /> : <Bookmark className="size-4 text-fg-3" aria-hidden="true" />}
              >
                {view.name}
                {view.team_id && view.user_id !== session?.id ? (
                  <span className="ml-1.5 text-xs text-fg-3">{t('views.byOwner', { owner: view.owner })}</span>
                ) : null}
              </MenuItem>
            ))}
            <MenuSeparator />
          </>
        ) : (
          <p className="px-2.5 py-2 text-13 text-fg-3">{t('views.empty')}</p>
        )}
        <MenuItem onSelect={() => setDialog('save')} icon={<BookmarkPlus className="size-4" aria-hidden="true" />}>
          {t('views.saveCurrent')}
        </MenuItem>
        {own.length ? (
          <MenuItem onSelect={() => setDialog('manage')} icon={<Settings2 className="size-4" aria-hidden="true" />}>
            {t('views.manage')}
          </MenuItem>
        ) : null}
      </Menu>
      {dialog === 'save' ? <SaveViewDialog kind={kind} filters={current} onClose={() => setDialog(null)} /> : null}
      {dialog === 'manage' ? <ManageViewsDialog views={own} onClose={() => setDialog(null)} /> : null}
    </>
  )
}
