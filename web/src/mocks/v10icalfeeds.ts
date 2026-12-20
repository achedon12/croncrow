// Calendar subscriptions (1.0.0, docs/ical.md): the demo account's secret
// iCalendar feeds, made, listed and revoked like the server does. The URL
// of a new one is a sample: nothing serves it in the demo.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { ICalFeed, ICalFeedInput } from '../lib/types'
import { isValidTag } from '../lib/filters'
import type { MockDb } from './db'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const NAME_MAX = 100
const FEEDS_MAX = 10
const DAYS_MAX = 31
const DEFAULT_DAYS = 14
const PREFIX = 'ccal_'
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/

/** A feed as kept in the demo's state, with its owner. */
export type MockICalFeed = Omit<ICalFeed, 'url'> & { user_id: number }

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function sampleToken(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(24))
  return PREFIX + btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function icalFeedHandlers(db: MockDb, authed: Wrap) {
  const feeds = () => (db.state.icalFeeds ??= [])
  const me = () => db.state.users[0]?.id ?? 1
  const view = ({ user_id: _user, ...feed }: MockICalFeed): ICalFeed => {
    void _user
    return feed
  }

  return [
    http.get(
      '/api/account/ical-feeds',
      authed(() => HttpResponse.json(feeds().filter((f) => f.user_id === me()).sort((a, b) => b.id - a.id).map(view))),
    ),
    http.post(
      '/api/account/ical-feeds',
      authed(async ({ request }) => {
        const body = (await request.json().catch(() => null)) as Partial<ICalFeedInput> | null
        if (!body || typeof body !== 'object') return error(400, 'invalid JSON body')
        const name = String(body.name ?? '').trim()
        if (!name || [...name].length > NAME_MAX || CONTROL.test(name)) return error(400, 'name is required (at most 100 characters)')
        const tag = String(body.tag ?? '').trim().toLowerCase()
        if (tag && !isValidTag(tag)) return error(400, 'tag must be 1 to 32 lowercase letters, digits, - or _')
        const days = body.days ?? DEFAULT_DAYS
        if (!Number.isInteger(days) || days < 1 || days > DAYS_MAX) return error(400, 'days must be between 1 and 31')
        const runs = body.runs ?? true
        const holidays = body.holidays ?? true
        const freezes = body.freezes ?? true
        if (!runs && !holidays && !freezes) return error(400, 'a subscription holds runs, holidays or freeze periods')
        const teams = sessionTeams(db)
        if (body.team_id != null && !teams.some((t) => t.id === body.team_id)) return error(404, 'team not found')
        if (body.host_id != null) {
          const host = db.hosts().find((h) => h.id === body.host_id)
          if (!host || !teams.some((t) => t.id === host.team_id)) return error(404, 'host not found')
        }
        if (feeds().filter((f) => f.user_id === me()).length >= FEEDS_MAX)
          return error(409, `too many calendar subscriptions (at most ${FEEDS_MAX}): revoke unused ones first`)
        const token = sampleToken()
        const feed: MockICalFeed = {
          id: Math.max(0, ...feeds().map((f) => f.id)) + 1,
          user_id: me(),
          name,
          prefix: token.slice(0, PREFIX.length + 4),
          team_id: body.team_id ?? null,
          host_id: body.host_id ?? null,
          tag,
          runs,
          holidays,
          freezes,
          days,
          created_at: db.now().toISOString(),
          last_fetched_at: null,
        }
        feeds().push(feed)
        db.record('ical_feed.create', 'ical_feed', feed.id, name)
        db.save()
        return HttpResponse.json({ ...view(feed), url: `${window.location.origin}/ical/${token}.ics` }, { status: 201 })
      }),
    ),
    http.delete(
      '/api/account/ical-feeds/:id',
      authed(({ params }) => {
        const id = Number(params.id)
        const index = feeds().findIndex((f) => f.id === id && f.user_id === me())
        if (index < 0) return error(404, 'calendar subscription not found')
        const [feed] = feeds().splice(index, 1)
        db.record('ical_feed.revoke', 'ical_feed', id, feed!.name)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
