import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CalendarPlus, CalendarSync, CircleCheck, Plus } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useHosts, useICalFeeds, useTags, useTeams } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import type { ICalFeed, ICalFeedInput } from '../../lib/types'
import { Panel } from '../../components/ui/Card'
import { Button } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { ConfirmDialog } from '../../components/ui/ConfirmDialog'
import { Checkbox, Field, Input, Select } from '../../components/ui/Form'
import { Badge } from '../../components/ui/Badge'
import { CodeBox } from '../../components/ui/CodeBox'
import { Callout, EmptyState, ErrorState, InlineError } from '../../components/ui/States'
import { LoadingRegion, SkeletonRows } from '../../components/ui/Skeleton'
import { RelativeTime } from '../../components/ui/RelativeTime'
import { useToast } from '../../components/ui/toast-context'

/** The server's limits (docs/ical.md). */
const NAME_MAX = 100
const DAYS = { min: 1, max: 31, default: 14 }
export const ICAL_FEEDS_MAX = 10
const INCLUDES = ['runs', 'holidays', 'freezes'] as const
type Include = (typeof INCLUDES)[number]
const INCLUDE_LABEL = { runs: 'ical.runs', holidays: 'ical.holidays', freezes: 'ical.freezes' } as const

function CreateFeedDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (feed: ICalFeed) => void }) {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const teams = useTeams()
  const hosts = useHosts()
  const tags = useTags()
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [include, setInclude] = useState<Record<Include, boolean>>({ runs: true, holidays: true, freezes: true })
  const create = useMutation({
    mutationFn: (input: ICalFeedInput) => api.createICalFeed(input),
    onSuccess: (feed) => {
      void queryClient.invalidateQueries({ queryKey: keys.icalFeeds })
      onCreated(feed)
    },
  })
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const form = new FormData(event.currentTarget)
    const name = String(form.get('name')).trim()
    const days = Number(form.get('days'))
    const tag = String(form.get('tag') ?? '')
    const found: Record<string, string> = {}
    if (!name) found.name = t('channels.required')
    else if (name.length > NAME_MAX) found.name = t('checks.nameTooLong', { max: NAME_MAX })
    if (!Number.isInteger(days) || days < DAYS.min || days > DAYS.max) found.days = t('settings.range', DAYS)
    if (!INCLUDES.some((key) => include[key])) found.include = t('ical.nothing')
    setErrors(found)
    if (Object.keys(found).length) return
    const team = Number(form.get('team')) || undefined
    const host = Number(form.get('host')) || undefined
    create.mutate({ name, days, ...include, ...(team ? { team_id: team } : {}), ...(host ? { host_id: host } : {}), ...(tag ? { tag } : {}) })
  }
  return (
    <Dialog
      open
      onClose={onClose}
      title={t('ical.create')}
      description={t('ical.createLead')}
      icon={<CalendarPlus className="size-5" aria-hidden="true" />}
      footer={
        <>
          <Button onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" form="ical-feed-form" variant="primary" loading={create.isPending}>
            {t('ical.create')}
          </Button>
        </>
      }
    >
      <form id="ical-feed-form" onSubmit={submit} className="space-y-4" noValidate>
        <Field label={t('ical.name')} error={errors.name}>
          <Input name="name" placeholder={t('ical.namePlaceholder')} autoComplete="off" required />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('ical.team')}>
            <Select name="team" defaultValue="">
              <option value="">{t('ical.anyTeam')}</option>
              {(teams.data ?? []).map((team) => (
                <option key={team.id} value={team.id}>
                  {team.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('ical.host')}>
            <Select name="host" defaultValue="">
              <option value="">{t('ical.anyHost')}</option>
              {(hosts.data ?? []).map((host) => (
                <option key={host.id} value={host.id}>
                  {host.hostname}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('ical.tag')}>
            <Select name="tag" defaultValue="">
              <option value="">{t('ical.anyTag')}</option>
              {(tags.data ?? []).map((tag) => (
                <option key={tag.tag} value={tag.tag}>
                  {tag.tag}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={t('ical.days')} help={t('ical.daysHelp')} error={errors.days}>
            <Input name="days" type="number" inputMode="numeric" min={DAYS.min} max={DAYS.max} defaultValue={DAYS.default} className="tabular" />
          </Field>
        </div>
        <fieldset>
          <legend className="text-13 font-medium text-fg">{t('ical.include')}</legend>
          <div className="mt-2 grid gap-2 sm:grid-cols-3">
            {INCLUDES.map((key) => (
              <Checkbox
                key={key}
                name={`include-${key}`}
                label={t(INCLUDE_LABEL[key])}
                checked={include[key]}
                onChange={(event) => setInclude((current) => ({ ...current, [key]: event.target.checked }))}
              />
            ))}
          </div>
          {errors.include ? <InlineError>{errors.include}</InlineError> : null}
        </fieldset>
        {create.isError ? <InlineError>{errorMessage(create.error, t)}</InlineError> : null}
      </form>
    </Dialog>
  )
}

/** The filters of a feed, as badges. */
function FeedFilters({ feed }: { feed: ICalFeed }) {
  const { t, tn } = useI18n()
  const teams = useTeams()
  const hosts = useHosts()
  const team = feed.team_id != null ? (teams.data?.find((x) => x.id === feed.team_id)?.name ?? `#${feed.team_id}`) : null
  const host = feed.host_id != null ? (hosts.data?.find((x) => x.id === feed.host_id)?.hostname ?? `#${feed.host_id}`) : null
  return (
    <div className="mt-1.5 flex flex-wrap gap-1" aria-label={t('ical.filters')}>
      {INCLUDES.filter((key) => feed[key]).map((key) => (
        <Badge key={key} tone="neutral">
          {t(INCLUDE_LABEL[key])}
        </Badge>
      ))}
      <Badge tone="info">{tn('ical.daysCount', feed.days)}</Badge>
      {team ? <Badge tone="accent">{t('ical.teamIs', { name: team })}</Badge> : null}
      {host ? <Badge tone="accent">{t('ical.hostIs', { name: host })}</Badge> : null}
      {feed.tag ? <Badge tone="accent">{t('ical.tagIs', { tag: feed.tag })}</Badge> : null}
    </div>
  )
}

/** Settings → Account: the account's calendar subscriptions (docs/ical.md). */
export function IcalFeedsPanel() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  const feeds = useICalFeeds()
  const [creating, setCreating] = useState(0)
  const [created, setCreated] = useState<ICalFeed | null>(null)
  const [revoking, setRevoking] = useState<ICalFeed | null>(null)
  const revoke = useMutation({
    mutationFn: (id: number) => api.deleteICalFeed(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: keys.icalFeeds })
      setRevoking(null)
      toast.show(t('ical.revoked'), 'success')
    },
  })
  const full = (feeds.data?.length ?? 0) >= ICAL_FEEDS_MAX
  return (
    <>
      <Panel
        id="ical-feeds"
        title={t('ical.title')}
        description={t('ical.lead')}
        icon={<CalendarSync className="size-4" aria-hidden="true" />}
        actions={
          <Button size="sm" variant="primary" onClick={() => setCreating(Date.now())} disabled={full} icon={<Plus className="size-4" aria-hidden="true" />}>
            {t('ical.create')}
          </Button>
        }
        bodyClassName="p-0 sm:p-0"
      >
        {feeds.isPending ? (
          <LoadingRegion label={t('common.loading')}>
            <SkeletonRows rows={2} />
          </LoadingRegion>
        ) : feeds.isError ? (
          <ErrorState error={feeds.error} onRetry={() => feeds.refetch()} />
        ) : feeds.data.length === 0 ? (
          <EmptyState icon={CalendarSync} title={t('ical.emptyTitle')} body={t('ical.emptyBody')} />
        ) : (
          <ul className="divide-y divide-border">
            {feeds.data.map((feed) => (
              <li key={feed.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3.5 sm:px-5">
                <div className="min-w-0 flex-1">
                  <p className="truncate font-medium text-fg">{feed.name}</p>
                  <p className="mt-0.5 font-mono text-xs text-fg-3" translate="no">
                    {feed.prefix}…
                  </p>
                  <FeedFilters feed={feed} />
                </div>
                <dl className="grid grid-cols-2 gap-x-6 text-13">
                  <div>
                    <dt className="text-xs text-fg-3">{t('agents.created')}</dt>
                    <dd className="mt-0.5 text-fg-2">
                      <RelativeTime value={feed.created_at} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-fg-3">{t('ical.lastFetched')}</dt>
                    <dd className="mt-0.5 text-fg-2">{feed.last_fetched_at ? <RelativeTime value={feed.last_fetched_at} /> : t('common.never')}</dd>
                  </div>
                </dl>
                <Button size="sm" variant="danger-ghost" onClick={() => setRevoking(feed)} aria-label={t('ical.revokeAction', { name: feed.name })}>
                  {t('agents.revoke')}
                </Button>
              </li>
            ))}
          </ul>
        )}
        {full ? <p className="border-t border-border px-4 py-3 text-xs text-fg-3 sm:px-5">{t('ical.full', { max: ICAL_FEEDS_MAX })}</p> : null}
      </Panel>

      {creating ? (
        <CreateFeedDialog
          key={creating}
          onClose={() => setCreating(0)}
          onCreated={(feed) => {
            setCreating(0)
            setCreated(feed)
          }}
        />
      ) : null}
      <Dialog
        open={created !== null}
        onClose={() => setCreated(null)}
        title={t('ical.createdTitle')}
        description={t('ical.createdLead')}
        icon={<CircleCheck className="size-5" aria-hidden="true" />}
        size="lg"
        footer={
          <Button variant="primary" onClick={() => setCreated(null)}>
            {t('agents.done')}
          </Button>
        }
      >
        {created?.url ? (
          <div className="space-y-4">
            <CodeBox text={created.url} prompt={false} testId="ical-url" label={t('ical.url')} />
            {import.meta.env.MODE === 'mock' ? <Callout>{t('ical.demo')}</Callout> : null}
            <Callout tone="warning">{t('ical.shownOnce')}</Callout>
          </div>
        ) : null}
      </Dialog>
      <ConfirmDialog
        open={revoking !== null}
        title={t('agents.revokeTitle', { name: revoking?.name ?? '' })}
        body={t('ical.revokeBody')}
        confirmLabel={t('agents.revoke')}
        danger
        onConfirm={() => revoking && revoke.mutate(revoking.id)}
        onClose={() => setRevoking(null)}
        pending={revoke.isPending}
        error={revoke.isError ? errorMessage(revoke.error, t) : null}
      />
    </>
  )
}
