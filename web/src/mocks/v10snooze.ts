// Snooze links (1.0.0, docs/incidents.md#acknowledge-or-snooze-from-the-notification):
// a notification's link silenced a job for a while, recorded as a silence
// of the job made by the link. The server makes them on POST /ack/{token},
// a public page the demo does not serve; the demo has one, ended, from
// the sitemap job's failure three days ago.
import type { MockSilence } from './extras'

const HOUR = 3_600_000

export function snoozeSilences(now: Date): MockSilence[] {
  const at = (ms: number) => {
    const d = new Date(now.getTime() - ms)
    d.setUTCSeconds(0, 0)
    return d.toISOString()
  }
  return [
    {
      id: 3,
      scope: 'job',
      host_id: 1,
      job_id: 2,
      reason: 'Snoozed for 4h from a notification: sitemap-generate failed on web-1',
      starts_at: at(72 * HOUR),
      ends_at: at(68 * HOUR),
      weekly: null,
      created_at: at(72 * HOUR),
      created_by: { kind: 'link', name: '#ops-alerts' },
    },
  ]
}
