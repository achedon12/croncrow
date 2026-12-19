import { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarOff, Link2, Tag, X } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useHolidayCalendars } from '../../lib/queries'
import { useCan } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import type { Job, JobDetail } from '../../lib/types'
import { Panel } from '../ui/Card'
import { Button, IconButton } from '../ui/Button'
import { Select, Switch } from '../ui/Form'
import { useToast } from '../ui/toast-context'

/**
 * The holiday calendars covering a job (attached to it, or through its tags), whether it skips
 * their holidays, and for editors attaching it to another calendar of its team. Hidden when no
 * calendar covers the job and the user may not change that.
 */
export function JobHolidaysPanel({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const covering = useHolidayCalendars(job.id)
  const all = useHolidayCalendars()
  const canEdit = useCan(job.team_id, 'editor')
  const [pick, setPick] = useState('')
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ['holiday-calendars'] })
    void queryClient.invalidateQueries({ queryKey: ['calendar'] })
  }
  const skip = useMutation({
    mutationFn: (value: boolean) => api.updateJob(job.id, { skip_holidays: value }),
    onSuccess: (updated: Job | undefined) => {
      queryClient.setQueryData<JobDetail>(keys.job(job.id), (old) => (old && updated ? { ...old, skip_holidays: updated.skip_holidays } : old))
      void queryClient.invalidateQueries({ queryKey: ['calendar'] })
      toast.show(t('job.settingsSaved'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const attach = useMutation({
    mutationFn: (calendar: number) => api.attachHolidayJob(calendar, job.id),
    onSuccess: () => {
      refresh()
      setPick('')
      toast.show(t('holidays.attached'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const detach = useMutation({
    mutationFn: (calendar: number) => api.detachHolidayJob(calendar, job.id),
    onSuccess: () => {
      refresh()
      toast.show(t('holidays.detached'), 'success')
    },
    onError: (error) => toast.show(errorMessage(error, t), 'error'),
  })
  const list = covering.data ?? []
  if (!covering.isSuccess || job.removed || (!list.length && !canEdit)) return null
  const attachedIds = new Set(list.filter((c) => c.jobs.some((j) => j.id === job.id)).map((c) => c.id))
  const choices = (all.data ?? []).filter((c) => c.team_id === job.team_id && !attachedIds.has(c.id))
  return (
    <Panel id="holidays" title={t('holidays.jobPanel')} icon={<CalendarOff className="size-4" aria-hidden="true" />}>
      <div className="space-y-4">
        <Switch
          checked={job.skip_holidays ?? false}
          onChange={(value) => skip.mutate(value)}
          disabled={!canEdit || skip.isPending}
          label={t('holidays.skip')}
          description={t('holidays.skipHelp')}
        />
        {list.length ? (
          <ul className="divide-y divide-border border-t border-border">
            {list.map((c) => {
              const direct = attachedIds.has(c.id)
              const viaTags = c.tags.filter((tag) => (job.effective_tags ?? []).includes(tag))
              return (
                <li key={c.id} className="flex min-w-0 items-center gap-3 py-2">
                  <div className="min-w-0 flex-1">
                    <Link to={`/holidays/${c.id}`} className="block truncate text-sm font-medium text-fg hover:underline">
                      {c.name}
                    </Link>
                    <p className="flex min-w-0 items-center gap-1 text-xs text-fg-3">
                      {direct ? <Link2 className="size-3.5 shrink-0" aria-hidden="true" /> : <Tag className="size-3.5 shrink-0" aria-hidden="true" />}
                      <span className="truncate">
                        {direct ? t('holidays.attachedDirectly') : t('holidays.viaTags', { tags: viaTags.join(', ') })}
                        {' · '}
                        <span translate="no">{c.timezone}</span>
                      </span>
                    </p>
                  </div>
                  {canEdit && direct ? (
                    <IconButton label={t('holidays.detachFrom', { calendar: c.name })} onClick={() => detach.mutate(c.id)} disabled={detach.isPending}>
                      <X className="size-4" aria-hidden="true" />
                    </IconButton>
                  ) : null}
                </li>
              )
            })}
          </ul>
        ) : (
          <p className="text-sm text-fg-3">{t('holidays.jobPanelEmpty')}</p>
        )}
        {canEdit && choices.length ? (
          <form
            className="flex flex-wrap items-end gap-2"
            onSubmit={(event) => {
              event.preventDefault()
              if (pick) attach.mutate(Number(pick))
            }}
          >
            <Select aria-label={t('holidays.attachTo')} value={pick} onChange={(event) => setPick(event.target.value)} wrapperClassName="min-w-0 flex-1 sm:max-w-72">
              <option value="">{t('holidays.attachTo')}</option>
              {choices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
            <Button type="submit" size="sm" disabled={!pick} loading={attach.isPending}>
              {t('holidays.attach')}
            </Button>
          </form>
        ) : null}
      </div>
    </Panel>
  )
}
