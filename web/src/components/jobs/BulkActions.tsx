import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ArrowRightLeft, BellOff, Tag, Tags, UserRoundCheck, X } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useTeamMembers } from '../../lib/queries'
import { useIsAdmin, useTeamsWith } from '../../lib/session'
import { useTeamName } from '../../lib/teams'
import { BULK_SILENCE_MINUTES, bulkOutcome } from '../../lib/bulk'
import { formatSpan, SILENCE_REASON_MAX } from '../../lib/silences'
import { isValidTag } from '../../lib/filters'
import { useI18n } from '../../i18n/useI18n'
import type { BulkAction, BulkJobsInput, Job } from '../../lib/types'
import { Dialog } from '../ui/Dialog'
import { Button } from '../ui/Button'
import { Field, Input, Select } from '../ui/Form'
import { InlineError } from '../ui/States'
import { useToast } from '../ui/toast-context'

const ICONS = { add_tag: Tag, remove_tag: Tags, silence: BellOff, set_owner: UserRoundCheck, move_team: ArrowRightLeft } as const
const LABELS = { add_tag: 'bulk.addTag', remove_tag: 'bulk.removeTag', silence: 'bulk.silence', set_owner: 'bulk.owner', move_team: 'bulk.move' } as const

/** What a select value means as an owner: "", "user:<id>" or "team:<id>". */
function ownerOf(value: string): BulkJobsInput['owner'] {
  const [kind, id] = value.split(':')
  if (kind === 'user') return { user_id: Number(id) }
  if (kind === 'team') return { team_id: Number(id) }
  return null
}

/** The form of one action, applied to the selected jobs. */
function BulkDialog({ action, jobs, onClose, onDone }: { action: BulkAction; jobs: Job[]; onClose: () => void; onDone: () => void }) {
  const { t, tn, locale } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const teamName = useTeamName()
  const adminTeams = useTeamsWith('admin')
  const teams = [...new Set(jobs.map((job) => job.team_id))]
  const single = teams.length === 1 ? teams[0] : undefined
  const members = useTeamMembers(single ?? 0, action === 'set_owner' && single !== undefined)
  const [tag, setTag] = useState('')
  const [minutes, setMinutes] = useState<number>(BULK_SILENCE_MINUTES[0])
  const [reason, setReason] = useState('')
  const [owner, setOwner] = useState('')
  const [team, setTeam] = useState(String(adminTeams[0]?.id ?? ''))
  const [error, setError] = useState('')

  const apply = useMutation({
    mutationFn: (body: BulkJobsInput) => api.bulkJobs(body),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: ['jobs'] })
      void queryClient.invalidateQueries({ queryKey: keys.tags })
      void queryClient.invalidateQueries({ queryKey: keys.silences })
      const outcome = bulkOutcome(result)
      if (outcome === 'success') toast.show(tn('bulk.updated', result.updated), 'success')
      else if (outcome === 'nothing') toast.show(t('bulk.nothing'), 'info')
      else toast.show(t('bulk.partial', { updated: result.updated, unchanged: result.unchanged, refused: result.refused }), 'error')
      onDone()
    },
    onError: (err) => setError(errorMessage(err, t)),
  })

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setError('')
    const body: BulkJobsInput = { job_ids: jobs.map((job) => job.id), action }
    switch (action) {
      case 'add_tag':
      case 'remove_tag': {
        const value = tag.trim().toLowerCase()
        if (!isValidTag(value)) {
          setError(t('bulk.tagInvalid'))
          return
        }
        body.tag = value
        break
      }
      case 'silence':
        body.duration_minutes = minutes
        if (reason.trim()) body.reason = reason.trim()
        break
      case 'set_owner':
        body.owner = ownerOf(owner)
        break
      case 'move_team':
        body.team_id = team === 'host' ? null : Number(team)
        break
    }
    apply.mutate(body)
  }

  const Icon = ICONS[action]
  return (
    <Dialog
      open
      onClose={onClose}
      title={t(LABELS[action])}
      description={tn('bulk.selected', jobs.length)}
      icon={<Icon className="size-4" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="bulk-form" variant="primary" loading={apply.isPending}>
            {tn('bulk.apply', jobs.length)}
          </Button>
        </>
      }
    >
      <form id="bulk-form" onSubmit={submit} className="space-y-4" noValidate>
        {action === 'add_tag' || action === 'remove_tag' ? (
          <Field label={t('bulk.tag')} help={t('bulk.tagHelp')}>
            <Input name="tag" value={tag} onChange={(event) => setTag(event.target.value)} maxLength={32} autoComplete="off" spellCheck={false} required />
          </Field>
        ) : null}
        {action === 'silence' ? (
          <>
            <Field label={t('bulk.duration')} help={t('bulk.silenceHelp')}>
              <Select name="duration" value={minutes} onChange={(event) => setMinutes(Number(event.target.value))}>
                {BULK_SILENCE_MINUTES.map((value) => (
                  <option key={value} value={value}>
                    {formatSpan(value, locale)}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={t('bulk.reason')} optional={t('common.optional')}>
              <Input name="reason" value={reason} onChange={(event) => setReason(event.target.value)} maxLength={SILENCE_REASON_MAX} />
            </Field>
          </>
        ) : null}
        {action === 'set_owner' ? (
          <Field label={t('bulk.ownerField')} help={single === undefined ? t('bulk.ownerManyTeams') : t('bulk.ownerHelp')}>
            <Select name="owner" value={owner} onChange={(event) => setOwner(event.target.value)}>
              <option value="">{t('owners.none')}</option>
              {teams.map((id) => (
                <option key={id} value={`team:${id}`}>
                  {t('owners.teamOwner', { team: teamName(id) || String(id) })}
                </option>
              ))}
              {(members.data ?? []).map((m) => (
                <option key={m.user_id} value={`user:${m.user_id}`}>
                  {m.email}
                </option>
              ))}
            </Select>
          </Field>
        ) : null}
        {action === 'move_team' ? (
          <Field label={t('bulk.team')} help={t('bulk.moveHelp')}>
            <Select name="team" value={team} onChange={(event) => setTeam(event.target.value)}>
              {adminTeams.map((tm) => (
                <option key={tm.id} value={tm.id}>
                  {tm.name}
                </option>
              ))}
              <option value="host">{t('teams.backToHost')}</option>
            </Select>
          </Field>
        ) : null}
        {error ? <InlineError>{error}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/**
 * The bar of actions on the selected jobs: sticky at the bottom of the
 * list on a computer, a sheet along the bottom of the screen on a phone.
 * Only the actions the caller may take are offered; the server checks
 * each job anyway.
 */
export function BulkBar({ jobs, onClear, onDone }: { jobs: Job[]; onClear: () => void; onDone: () => void }) {
  const { t, tn } = useI18n()
  const isAdmin = useIsAdmin()
  const adminTeams = useTeamsWith('admin')
  const [action, setAction] = useState<BulkAction | null>(null)
  const canMove = isAdmin || adminTeams.length > 0
  const actions: BulkAction[] = ['add_tag', 'remove_tag', 'silence', 'set_owner', ...(canMove ? (['move_team'] as const) : [])]
  if (jobs.length === 0) return null
  return (
    <>
      <div
        role="region"
        aria-label={t('bulk.actions')}
        className="fixed inset-x-0 bottom-0 z-30 border-t border-border bg-surface/95 px-4 pt-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))] shadow-lg backdrop-blur md:sticky md:bottom-4 md:mt-3 md:rounded-xl md:border md:pb-3"
      >
        <div className="flex flex-wrap items-center gap-2">
          <p className="tabular mr-auto text-sm font-medium text-fg" aria-live="polite">
            {tn('bulk.selected', jobs.length)}
          </p>
          <Button size="sm" variant="ghost" onClick={onClear} icon={<X className="size-4" aria-hidden="true" />}>
            {t('bulk.clear')}
          </Button>
        </div>
        <div className="mt-2 grid grid-cols-2 gap-2 sm:flex sm:flex-wrap">
          {actions.map((a) => {
            const Icon = ICONS[a]
            return (
              <Button key={a} size="sm" onClick={() => setAction(a)} icon={<Icon className="size-4" aria-hidden="true" />}>
                {t(LABELS[a])}
              </Button>
            )
          })}
        </div>
      </div>
      {action ? (
        <BulkDialog
          key={action}
          action={action}
          jobs={jobs}
          onClose={() => setAction(null)}
          onDone={() => {
            setAction(null)
            onDone()
          }}
        />
      ) : null}
    </>
  )
}
