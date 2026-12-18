import type { Job, JobType } from './types'

export type PeriodUnit = 'minutes' | 'hours' | 'days'

export const PERIOD_SECONDS: Record<PeriodUnit, number> = { minutes: 60, hours: 3600, days: 86400 }
/** Bounds of a period, in seconds (as the server checks them). */
export const PERIOD = { min: 60, max: 366 * 86400 }
export const CHECK_GRACE = { min: 1, max: 7 * 24 * 60 }
export const CHECK_NAME_MAX = 100

/** A period in seconds as a number and the largest unit that divides it. */
export function splitPeriod(seconds: number): { value: number; unit: PeriodUnit } {
  if (seconds % PERIOD_SECONDS.days === 0) return { value: seconds / PERIOD_SECONDS.days, unit: 'days' }
  if (seconds % PERIOD_SECONDS.hours === 0) return { value: seconds / PERIOD_SECONDS.hours, unit: 'hours' }
  return { value: Math.round(seconds / 60), unit: 'minutes' }
}

/** Push checks live on a virtual host: show "Push check" where a host name would be. */
export function isPush(job: { type: JobType }) {
  return job.type === 'push'
}

export type SnippetKind = 'curl' | 'wget' | 'powershell' | 'kubernetes'
export const SNIPPET_KINDS: SnippetKind[] = ['curl', 'wget', 'powershell', 'kubernetes']

const shellQuote = (value: string) => `'${value.replaceAll("'", `'\\''`)}'`

/** Copy-paste snippets for a ping URL. */
export function snippets(url: string, name: string): Record<SnippetKind, string> {
  const q = shellQuote(url)
  const slug =
    name
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 40) || 'job'
  return {
    curl: [
      `curl -fsS -m 10 --retry 5 -o /dev/null ${q}`,
      '',
      `curl -fsS -m 10 --retry 5 -o /dev/null ${shellQuote(url + '/start')}`,
      `output=$(/path/to/job.sh 2>&1); code=$?`,
      `curl -fsS -m 10 --retry 5 -o /dev/null --data-binary "$output" ${q}/$code`,
    ].join('\n'),
    wget: [
      `wget -q -T 10 -t 5 -O /dev/null ${q}`,
      '',
      `/path/to/job.sh && wget -q -T 10 -t 5 -O /dev/null ${q} || wget -q -T 10 -t 5 -O /dev/null ${shellQuote(url + '/fail')}`,
    ].join('\n'),
    powershell: [
      `Invoke-RestMethod -Uri '${url.replaceAll("'", "''")}' -TimeoutSec 10 | Out-Null`,
      '',
      'try {',
      '  & C:\\Scripts\\job.ps1',
      `  Invoke-RestMethod -Uri '${url.replaceAll("'", "''")}' -TimeoutSec 10 | Out-Null`,
      '} catch {',
      `  Invoke-RestMethod -Uri '${url.replaceAll("'", "''")}/fail' -Method Post -Body $_.ToString() -TimeoutSec 10 | Out-Null`,
      '}',
    ].join('\n'),
    kubernetes: [
      'apiVersion: batch/v1',
      'kind: CronJob',
      'metadata:',
      `  name: ${slug}`,
      'spec:',
      '  schedule: "0 3 * * *"',
      '  jobTemplate:',
      '    spec:',
      '      template:',
      '        spec:',
      '          restartPolicy: Never',
      '          containers:',
      '            - name: job',
      '              image: alpine:3',
      '              command: ["/bin/sh", "-c"]',
      '              args:',
      '                - >-',
      `                  wget -q -T 10 -O /dev/null ${q}/start;`,
      '                  /path/to/job.sh;',
      `                  wget -q -T 10 -O /dev/null ${q}/$?`,
    ].join('\n'),
  }
}

/** The jobs list shows checks with the others; this sorts problems first. */
export function sortChecks(checks: Job[]): Job[] {
  const rank: Record<Job['status'], number> = { failing: 0, missed: 1, running: 2, unknown: 3, ok: 4 }
  return [...checks].sort((a, b) => rank[a.status] - rank[b.status] || a.label.localeCompare(b.label))
}
