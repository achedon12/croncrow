// Demo data for the mock API: four servers, a Windows server, a Kubernetes cluster and a Docker host,
// about 30 jobs of every type, failures, a missed run, an offline host and outputs
// with ANSI colours. Times are relative to
// `now` so the demo always looks current.
import type { Alert, Channel, EnrollmentToken, Host, Job, JobStatus, JobType, Run, RunSource, RunStatus, Settings } from '../lib/types'
import { WINDOWS_HOSTS, WINDOWS_JOBS } from './windows'
import { BSD_HOSTS, BSD_JOBS } from './macos'
import { NOMAD_JOBS } from './v09nomad'
import { HYGIENE_JOBS } from './v09hygiene'

const MIN = 60_000
const HOUR = 60 * MIN
const DAY = 24 * HOUR

const ESC = '\u001b['
const c = {
  reset: `${ESC}0m`,
  bold: `${ESC}1m`,
  dim: `${ESC}2m`,
  red: `${ESC}31m`,
  green: `${ESC}32m`,
  yellow: `${ESC}33m`,
  blue: `${ESC}34m`,
  magenta: `${ESC}35m`,
  cyan: `${ESC}36m`,
  grey: `${ESC}90m`,
  boldRed: `${ESC}1;31m`,
  boldGreen: `${ESC}1;32m`,
}

export interface HostSeed extends Omit<Host, 'job_count' | 'failing_count' | 'last_seen_at'> {
  last_seen_ago: number
}

export const HOSTS: HostSeed[] = [
  {
    id: 1,
    hostname: 'web-1',
    os: 'Ubuntu 24.04.1 LTS',
    kernel: '6.8.0-49-generic',
    arch: 'x86_64',
    timezone: 'Europe/Paris',
    agent_version: '0.2.0',
    log_source: 'journald',
    allow_crontab_edits: true,
    status: 'online',
    last_seen_ago: 20_000,
  },
  {
    id: 2,
    hostname: 'db-1',
    os: 'Debian GNU/Linux 12 (bookworm)',
    kernel: '6.1.0-28-amd64',
    arch: 'x86_64',
    timezone: 'Europe/Paris',
    agent_version: '0.2.0',
    log_source: 'journald',
    allow_crontab_edits: true,
    status: 'online',
    last_seen_ago: 35_000,
  },
  {
    id: 3,
    hostname: 'backup-1',
    os: 'Rocky Linux 9.5 (Blue Onyx)',
    kernel: '5.14.0-503.14.1.el9_5.x86_64',
    arch: 'x86_64',
    timezone: 'UTC',
    agent_version: '0.1.0',
    log_source: '/var/log/cron',
    allow_crontab_edits: false,
    status: 'online',
    last_seen_ago: 50_000,
  },
  {
    id: 4,
    hostname: 'pi-garage',
    os: 'Raspberry Pi OS 12 (bookworm)',
    kernel: '6.6.62+rpt-rpi-v8',
    arch: 'aarch64',
    timezone: 'Europe/Paris',
    agent_version: '0.2.0',
    log_source: 'syslog',
    allow_crontab_edits: true,
    status: 'offline',
    last_seen_ago: 3 * HOUR + 12 * MIN,
  },
  {
    // An agent in cluster mode: the host is the cluster.
    id: 5,
    hostname: 'k8s-prod',
    os: 'Kubernetes v1.31.2',
    kernel: '',
    arch: 'amd64',
    timezone: 'UTC',
    agent_version: '0.3.0',
    log_source: 'kubernetes',
    allow_crontab_edits: false,
    status: 'online',
    last_seen_ago: 15_000,
  },
  {
    // Reads the Ofelia labels of its containers, and the periodic jobs of
    // the Nomad cluster it is a client of.
    id: 6,
    hostname: 'docker-1',
    os: 'Debian GNU/Linux 12 (bookworm)',
    kernel: '6.1.0-28-amd64',
    arch: 'x86_64',
    timezone: 'Europe/Paris',
    agent_version: '0.3.0',
    log_source: 'journald',
    allow_crontab_edits: true,
    status: 'online',
    last_seen_ago: 25_000,
  },
  ...WINDOWS_HOSTS,
  ...BSD_HOSTS,
]

type OutputKind =
  | 'artisan'
  | 'sitemap-fail'
  | 'pg-backup'
  | 'pg-dump-fail'
  | 'logrotate'
  | 'certbot'
  | 'apt'
  | 'replication'
  | 'fstrim'
  | 'tmpfiles'
  | 'dnf'
  | 'sensors'
  | 'purge'
  | 'k8s-report'
  | 'k8s-backup-fail'
  | 'k8s-cleanup'
  | 'nginx-reload'
  | 'restic'
  | 'none'

export interface JobSeed {
  id: number
  host_id: number
  label: string
  type: JobType
  source: string
  line: number | null
  user: string
  schedule: string
  command: string
  unit?: string
  service?: string
  description?: string
  /** Minutes between runs, to build the history and the next runs. */
  every: number
  /** Local start time of daily or weekly jobs (dow: 0 = Sunday). */
  at?: { h: number; m: number; dow?: number }
  /** Minutes past local midnight of the first slot, for jobs that run several times a day. */
  offset?: number
  status: JobStatus
  runSource: RunSource
  output: OutputKind
  full_tracking?: boolean
  trackable?: boolean
  /** How many of the latest runs failed. */
  failures?: number
  muted?: boolean
  grace?: number
  /** The schedule's own zone, when not the host's (a CronJob's spec.timeZone). */
  timezone?: string
  suspended?: boolean
  container?: string
  image?: string
  prohibit_overlap?: boolean
}

export const JOBS: JobSeed[] = [
  // web-1
  { id: 1, host_id: 1, label: 'artisan schedule:run', type: 'cron', source: '/var/spool/cron/crontabs/www-data', line: 3, user: 'www-data', schedule: '*/5 * * * *', command: 'cd /var/www/shop && php artisan schedule:run >> /dev/null 2>&1', every: 5, offset: 0, status: 'ok', runSource: 'wrapper', output: 'artisan', full_tracking: true },
  { id: 2, host_id: 1, label: 'sitemap-generate.sh', type: 'cron', source: '/etc/cron.d/shop', line: 6, user: 'root', schedule: '30 2 * * *', command: '/usr/local/bin/sitemap-generate.sh --push', every: DAY / MIN, at: { h: 2, m: 30 }, status: 'failing', runSource: 'wrapper', output: 'sitemap-fail', full_tracking: true, failures: 2 },
  { id: 3, host_id: 1, label: 'purge-cache.sh', type: 'cron', source: '/var/spool/cron/crontabs/deploy', line: 2, user: 'deploy', schedule: '0 */2 * * *', command: '/home/deploy/bin/purge-cache.sh', every: 120, offset: 0, status: 'ok', runSource: 'wrapper', output: 'purge', full_tracking: true },
  { id: 4, host_id: 1, label: 'sessionclean', type: 'cron', source: '/etc/cron.d/php', line: 14, user: 'root', schedule: '09,39 * * * *', command: '[ -x /usr/lib/php/sessionclean ] && if [ ! -d /run/systemd/system ]; then /usr/lib/php/sessionclean; fi', every: 30, offset: 9, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 5, host_id: 1, label: 'logrotate.timer', type: 'timer', source: '/usr/lib/systemd/system/logrotate.timer', line: null, user: 'root', schedule: 'daily', command: '/usr/sbin/logrotate /etc/logrotate.conf', unit: 'logrotate.timer', service: 'logrotate.service', description: 'Daily rotation of log files', every: DAY / MIN, at: { h: 0, m: 0 }, status: 'ok', runSource: 'journal', output: 'logrotate', trackable: false },
  { id: 6, host_id: 1, label: 'certbot.timer', type: 'timer', source: '/usr/lib/systemd/system/certbot.timer', line: null, user: 'root', schedule: '*-*-* 00,12:00:00', command: '/usr/bin/certbot -q renew --no-random-sleep-on-renew', unit: 'certbot.timer', service: 'certbot.service', description: 'Run certbot twice daily', every: 12 * 60, offset: 0, status: 'ok', runSource: 'journal', output: 'certbot', trackable: false },
  { id: 7, host_id: 1, label: 'apt-daily-upgrade.timer', type: 'timer', source: '/usr/lib/systemd/system/apt-daily-upgrade.timer', line: null, user: 'root', schedule: '*-*-* 6:00', command: '/usr/lib/apt/apt.systemd.daily install', unit: 'apt-daily-upgrade.timer', service: 'apt-daily-upgrade.service', description: 'Daily apt upgrade and clean activities', every: DAY / MIN, at: { h: 6, m: 0 }, status: 'ok', runSource: 'journal', output: 'apt', trackable: false },
  { id: 8, host_id: 1, label: 'cron.daily', type: 'run-parts', source: '/etc/crontab', line: 17, user: 'root', schedule: '25 6 * * *', command: 'test -x /usr/sbin/anacron || { cd / && run-parts --report /etc/cron.daily; }', every: DAY / MIN, at: { h: 6, m: 25 }, status: 'unknown', runSource: 'cron-log', output: 'none', trackable: false },
  { id: 9, host_id: 1, label: 'cron.weekly', type: 'run-parts', source: '/etc/crontab', line: 18, user: 'root', schedule: '47 6 * * 7', command: 'test -x /usr/sbin/anacron || { cd / && run-parts --report /etc/cron.weekly; }', every: 7 * DAY / MIN, at: { h: 6, m: 47, dow: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none', trackable: false },
  // db-1
  { id: 10, host_id: 2, label: 'pg-backup.sh', type: 'cron', source: '/etc/cron.d/postgres', line: 4, user: 'postgres', schedule: '30 3 * * *', command: '/usr/local/bin/pg-backup.sh --all --compress=zstd', every: DAY / MIN, at: { h: 3, m: 30 }, status: 'ok', runSource: 'wrapper', output: 'pg-backup', full_tracking: true },
  { id: 11, host_id: 2, label: 'vacuumdb', type: 'cron', source: '/etc/cron.d/postgres', line: 7, user: 'postgres', schedule: '0 4 * * 0', command: 'vacuumdb --all --analyze-in-stages --quiet', every: 7 * DAY / MIN, at: { h: 4, m: 0, dow: 0 }, status: 'missed', runSource: 'cron-log', output: 'none' },
  { id: 12, host_id: 2, label: 'check-replication.sh', type: 'cron', source: '/var/spool/cron/crontabs/root', line: 5, user: 'root', schedule: '*/15 * * * *', command: '/opt/scripts/check-replication.sh --max-lag 30s', every: 15, offset: 0, status: 'running', runSource: 'wrapper', output: 'replication', full_tracking: true },
  { id: 13, host_id: 2, label: 'pg-dump-s3.timer', type: 'timer', source: '/etc/systemd/system/pg-dump-s3.timer', line: null, user: 'postgres', schedule: '*-*-* 01:30:00', command: '/usr/local/bin/pg-dump-s3 --bucket s3://acme-db-dumps', unit: 'pg-dump-s3.timer', service: 'pg-dump-s3.service', description: 'Nightly PostgreSQL dump to S3', every: DAY / MIN, at: { h: 1, m: 30 }, status: 'failing', runSource: 'journal', output: 'pg-dump-fail', trackable: false, failures: 1 },
  { id: 14, host_id: 2, label: 'fstrim.timer', type: 'timer', source: '/usr/lib/systemd/system/fstrim.timer', line: null, user: 'root', schedule: 'weekly', command: '/sbin/fstrim --listed-in /etc/fstab:/proc/self/mountinfo --verbose --quiet-unsupported', unit: 'fstrim.timer', service: 'fstrim.service', description: 'Discard unused filesystem blocks once a week', every: 7 * DAY / MIN, at: { h: 0, m: 0, dow: 1 }, status: 'ok', runSource: 'journal', output: 'fstrim', trackable: false },
  { id: 15, host_id: 2, label: 'warm-cache.sh', type: 'cron', source: '/var/spool/cron/crontabs/root', line: 2, user: 'root', schedule: '@reboot', command: '/opt/scripts/warm-cache.sh', every: 0, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 16, host_id: 2, label: 'systemd-tmpfiles-clean.timer', type: 'timer', source: '/usr/lib/systemd/system/systemd-tmpfiles-clean.timer', line: null, user: 'root', schedule: 'OnUnitActiveSec=1d', command: 'systemd-tmpfiles --clean', unit: 'systemd-tmpfiles-clean.timer', service: 'systemd-tmpfiles-clean.service', description: 'Daily Cleanup of Temporary Directories', every: DAY / MIN, status: 'ok', runSource: 'journal', output: 'tmpfiles', trackable: false },
  // backup-1 (crontab edits not allowed)
  { id: 17, host_id: 3, label: 'restic backup', type: 'cron', source: '/var/spool/cron/root', line: 1, user: 'root', schedule: '0 1 * * *', command: 'restic -r sftp:vault:/srv/restic backup /srv /etc --exclude-caches', every: DAY / MIN, at: { h: 1, m: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 18, host_id: 3, label: 'restic forget', type: 'cron', source: '/var/spool/cron/root', line: 2, user: 'root', schedule: '0 5 * * 1', command: 'restic -r sftp:vault:/srv/restic forget --keep-daily 7 --keep-weekly 5 --prune', every: 7 * DAY / MIN, at: { h: 5, m: 0, dow: 1 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 19, host_id: 3, label: 'sync-offsite.sh', type: 'cron', source: '/etc/cron.d/offsite', line: 3, user: 'root', schedule: '15 */6 * * *', command: '/usr/local/sbin/sync-offsite.sh', every: 6 * 60, offset: 15, status: 'unknown', runSource: 'cron-log', output: 'none', muted: true },
  { id: 20, host_id: 3, label: 'cron.weekly', type: 'anacron', source: '/etc/anacrontab', line: 12, user: 'root', schedule: '7', command: 'nice run-parts /etc/cron.weekly', every: 7 * DAY / MIN, status: 'unknown', runSource: 'cron-log', output: 'none', trackable: false },
  { id: 21, host_id: 3, label: 'cron.monthly', type: 'anacron', source: '/etc/anacrontab', line: 13, user: 'root', schedule: '@monthly', command: 'nice run-parts /etc/cron.monthly', every: 30 * DAY / MIN, status: 'unknown', runSource: 'cron-log', output: 'none', trackable: false },
  { id: 22, host_id: 3, label: 'dnf-makecache.timer', type: 'timer', source: '/usr/lib/systemd/system/dnf-makecache.timer', line: null, user: 'root', schedule: 'OnUnitInactiveSec=1h', command: '/usr/bin/dnf makecache --timer', unit: 'dnf-makecache.timer', service: 'dnf-makecache.service', description: 'dnf makecache --timer', every: 60, status: 'ok', runSource: 'journal', output: 'dnf', trackable: false },
  // pi-garage (offline)
  { id: 23, host_id: 4, label: 'read.py', type: 'cron', source: '/var/spool/cron/crontabs/pi', line: 4, user: 'pi', schedule: '*/10 * * * *', command: 'python3 /home/pi/sensors/read.py --push http://10.0.0.12:8086', every: 10, offset: 0, status: 'ok', runSource: 'wrapper', output: 'sensors', full_tracking: true },
  { id: 24, host_id: 4, label: 'garage-door-check.timer', type: 'timer', source: '/etc/systemd/system/garage-door-check.timer', line: null, user: 'pi', schedule: 'Mon..Fri *-*-* 07:00:00', command: '/home/pi/bin/garage-door-check', unit: 'garage-door-check.timer', service: 'garage-door-check.service', every: DAY / MIN, at: { h: 7, m: 0 }, status: 'missed', runSource: 'journal', output: 'none', trackable: false },
  { id: 25, host_id: 4, label: 'rotate-photos.sh', type: 'cron', source: '/var/spool/cron/crontabs/pi', line: 6, user: 'pi', schedule: '0 0 * * *', command: '/home/pi/bin/rotate-photos.sh /srv/camera', every: DAY / MIN, at: { h: 0, m: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  // k8s-prod (a Kubernetes cluster)
  { id: 26, host_id: 5, label: 'nightly-report', type: 'k8s-cronjob', source: 'reporting/nightly-report', line: null, user: '', schedule: '30 2 * * *', timezone: 'Europe/Paris', command: '/app/report --all --format=pdf', image: 'registry.example.com/acme/report:1.4.2', description: 'nightly-report', every: DAY / MIN, at: { h: 2, m: 30 }, status: 'ok', runSource: 'kubernetes', output: 'k8s-report', trackable: false },
  { id: 27, host_id: 5, label: 'db-snapshot', type: 'k8s-cronjob', source: 'shop/db-snapshot', line: null, user: '', schedule: '0 */6 * * *', command: 'pg_dump --format=custom --file=/snapshots/shop.dump shop', image: 'postgres:17.2', description: 'db-snapshot', every: 6 * 60, offset: 0, status: 'failing', runSource: 'kubernetes', output: 'k8s-backup-fail', trackable: false, failures: 1 },
  { id: 28, host_id: 5, label: 'cleanup-uploads', type: 'k8s-cronjob', source: 'shop/cleanup-uploads', line: null, user: '', schedule: '*/15 * * * *', command: 'alpine:3.20', image: 'alpine:3.20', description: 'cleanup-uploads', every: 15, offset: 0, status: 'ok', runSource: 'kubernetes', output: 'k8s-cleanup', trackable: false, suspended: true },
  // docker-1 (Ofelia labels)
  { id: 29, host_id: 6, label: 'reload', type: 'ofelia', source: 'web-nginx-1:ofelia.job-exec.reload', line: null, user: 'root', schedule: '0 0 4 * * *', timezone: 'Europe/Paris', command: 'nginx -s reload', container: 'web-nginx-1', description: 'reload', every: DAY / MIN, at: { h: 4, m: 0 }, status: 'ok', runSource: 'ofelia', output: 'nginx-reload', trackable: false },
  { id: 30, host_id: 6, label: 'backup', type: 'ofelia', source: 'ofelia:ofelia.job-run.backup', line: null, user: '', schedule: '@every 6h', timezone: 'Europe/Paris', command: 'backup /data --tag ofelia', image: 'restic/restic:0.17.3', description: 'backup', every: 6 * 60, status: 'ok', runSource: 'ofelia', output: 'restic', trackable: false },
  { id: 31, host_id: 6, label: 'docker system prune', type: 'cron', source: '/etc/cron.d/docker-prune', line: 2, user: 'root', schedule: '0 3 * * 0', command: 'docker system prune --force --filter until=168h', every: 7 * DAY / MIN, at: { h: 3, m: 0, dow: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  ...WINDOWS_JOBS,
  ...BSD_JOBS,
  ...NOMAD_JOBS,
  ...HYGIENE_JOBS,
  // docker-1: the shop's scheduler, still in the crontab it was copied
  // with when the shop moved off web-1 (the duplicates page finds it).
  { id: 40, host_id: 6, label: 'artisan schedule:run', type: 'cron', source: '/etc/cron.d/shop', line: 1, user: 'www-data', schedule: '*/5 * * * *', command: 'cd /var/www/shop  && php artisan schedule:run >> /dev/null 2>&1', every: 5, offset: 2, status: 'unknown', runSource: 'cron-log', output: 'none' },
]

/** Small deterministic PRNG so the demo looks the same on every load. */
function rng(seed: number) {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

function stamp(at: Date) {
  return at.toISOString().replace('T', ' ').slice(0, 19)
}

export function outputFor(kind: OutputKind, failed: boolean, at: Date, random: () => number): string {
  const ts = stamp(at)
  switch (kind) {
    case 'artisan':
      return [
        `${c.grey}${ts}${c.reset} Running scheduled command: ${c.yellow}'/usr/bin/php8.3' 'artisan' queue:prune-batches${c.reset}`,
        `${c.green}  DONE${c.reset}  queue:prune-batches ${c.grey}.................................. 41ms${c.reset}`,
        `${c.grey}${ts}${c.reset} Running scheduled command: ${c.yellow}'/usr/bin/php8.3' 'artisan' orders:sync --since=5m${c.reset}`,
        `  Synced ${c.bold}${Math.floor(random() * 40) + 3}${c.reset} orders from the marketplace`,
        `${c.green}  DONE${c.reset}  orders:sync ${c.grey}.......................................... 1.2s${c.reset}`,
        '',
      ].join('\n')
    case 'sitemap-fail':
      return failed
        ? [
            `${c.bold}sitemap-generate${c.reset} v2.4.1`,
            `${c.cyan}→${c.reset} Crawling https://shop.example.com …`,
            `${c.cyan}→${c.reset} 12 418 URLs collected in 38.4s`,
            `${c.cyan}→${c.reset} Writing sitemap-1.xml … sitemap-3.xml`,
            `${c.yellow}warning:${c.reset} 214 URLs answered 301, kept the target`,
            `${c.cyan}→${c.reset} Pushing to Search Console`,
            `${c.boldRed}error:${c.reset} ${c.red}request to https://www.googleapis.com/webmasters/v3/sites failed: 403 Forbidden${c.reset}`,
            `${c.red}  The service account key expired on 2026-12-01. Create a new key and update /etc/sitemap/credentials.json${c.reset}`,
            `${c.grey}exit status 1${c.reset}`,
            '',
          ].join('\n')
        : [
            `${c.bold}sitemap-generate${c.reset} v2.4.1`,
            `${c.cyan}→${c.reset} 12 390 URLs collected in 37.9s`,
            `${c.cyan}→${c.reset} Pushing to Search Console`,
            `${c.boldGreen}✔${c.reset} Sitemaps submitted`,
            '',
          ].join('\n')
    case 'purge':
      return `Purging page cache…\n${c.green}✔${c.reset} ${Math.floor(random() * 900) + 100} entries removed from varnish\n`
    case 'logrotate':
      return 'logrotate.service: Deactivated successfully.\nFinished logrotate.service - Rotate log files.\n'
    case 'certbot':
      return [
        'Saving debug log to /var/log/letsencrypt/letsencrypt.log',
        '',
        '- - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - -',
        'Processing /etc/letsencrypt/renewal/shop.example.com.conf',
        '- - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - -',
        'Certificate not yet due for renewal',
        '',
        'The following certificates are not due for renewal yet:',
        '  /etc/letsencrypt/live/shop.example.com/fullchain.pem expires on 2027-02-14 (skipped)',
        'No renewals were attempted.',
        '',
      ].join('\n')
    case 'apt':
      return [
        'Starting apt-daily-upgrade.service - Daily apt upgrade and clean activities...',
        'Reading package lists...',
        'Building dependency tree...',
        'Calculating upgrade...',
        '0 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.',
        'apt-daily-upgrade.service: Deactivated successfully.',
        '',
      ].join('\n')
    case 'pg-backup': {
      const lines = [`${c.bold}pg-backup${c.reset} starting (${ts} UTC)`]
      for (const db of ['shop', 'analytics', 'auth']) {
        const size = (random() * 900 + 40).toFixed(1)
        lines.push(`  ${c.cyan}${db.padEnd(10)}${c.reset} dumped ${c.bold}${size} MB${c.reset} → /backup/pg/${db}-${ts.slice(0, 10)}.sql.zst`)
      }
      lines.push(`  ${c.grey}pruned 3 dumps older than 14 days${c.reset}`)
      lines.push(`${c.boldGreen}✔ done${c.reset} in ${Math.floor(random() * 50) + 60}s`)
      lines.push('')
      return lines.join('\n')
    }
    case 'pg-dump-fail':
      return failed
        ? [
            'Starting pg-dump-s3.service - Nightly PostgreSQL dump to S3...',
            `pg-dump-s3[48211]: ${c.cyan}INFO${c.reset} dumping database "shop"`,
            `pg-dump-s3[48211]: ${c.cyan}INFO${c.reset} 1.4 GiB written to /tmp/pg-dump-s3.KQ2x/shop.dump`,
            `pg-dump-s3[48211]: ${c.cyan}INFO${c.reset} uploading to s3://acme-db-dumps/shop/${ts.slice(0, 10)}.dump`,
            `pg-dump-s3[48211]: ${c.boldRed}ERROR${c.reset} upload failed: ${c.red}RequestTimeTooSkewed: The difference between the request time and the current time is too large.${c.reset}`,
            `pg-dump-s3[48211]: ${c.yellow}HINT${c.reset} check that systemd-timesyncd or chrony is running on this host`,
            'pg-dump-s3.service: Main process exited, code=exited, status=2/INVALIDARGUMENT',
            'pg-dump-s3.service: Failed with result \'exit-code\'.',
            'Failed to start pg-dump-s3.service - Nightly PostgreSQL dump to S3.',
            '',
          ].join('\n')
        : [
            'Starting pg-dump-s3.service - Nightly PostgreSQL dump to S3...',
            `pg-dump-s3[41022]: ${c.cyan}INFO${c.reset} 1.4 GiB uploaded to s3://acme-db-dumps/shop/${ts.slice(0, 10)}.dump`,
            'pg-dump-s3.service: Deactivated successfully.',
            '',
          ].join('\n')
    case 'replication':
      return `checking replica db-2 … lag ${c.green}${(random() * 3).toFixed(2)}s${c.reset} (max 30s)\n`
    case 'fstrim':
      return '/var/lib/postgresql: 41.2 GiB (44236115968 bytes) trimmed on /dev/nvme1n1p1\n/: 8.7 GiB (9341558784 bytes) trimmed on /dev/nvme0n1p2\n'
    case 'tmpfiles':
      return 'Finished systemd-tmpfiles-clean.service - Cleanup of Temporary Directories.\n'
    case 'dnf':
      return 'Metadata cache created.\n'
    case 'sensors':
      return `${c.grey}[${ts}]${c.reset} temp=${(random() * 6 + 4).toFixed(1)}°C humidity=${Math.floor(random() * 20 + 60)}% door=${c.green}closed${c.reset} → pushed\n`
    case 'k8s-report':
      return [
        `${c.grey}${ts}${c.reset} ${c.cyan}INFO${c.reset} loading orders for ${at.toISOString().slice(0, 10)}`,
        `${c.grey}${ts}${c.reset} ${c.cyan}INFO${c.reset} ${Math.floor(random() * 3000) + 900} orders, ${Math.floor(random() * 40) + 12} refunds`,
        `${c.grey}${ts}${c.reset} ${c.cyan}INFO${c.reset} report written to s3://acme-reports/daily/${at.toISOString().slice(0, 10)}.pdf`,
        '',
      ].join('\n')
    case 'k8s-backup-fail':
      return failed
        ? [
            'pg_dump: error: connection to server at "shop-db.shop.svc.cluster.local" (10.43.12.8), port 5432 failed: FATAL:  remaining connection slots are reserved for roles with the SUPERUSER attribute',
            '[croncrow: Job failed: BackoffLimitExceeded: Job has reached the specified backoff limit]',
            '',
          ].join('\n')
        : `pg_dump: dumped ${(random() * 2 + 3).toFixed(1)} GB to /snapshots/shop.dump\n`
    case 'k8s-cleanup':
      return `removed ${Math.floor(random() * 60)} expired uploads from /data/tmp\n`
    case 'nginx-reload':
      return 'signal process started\n'
    case 'restic':
      return [
        'using parent snapshot 4f2a9c1e',
        `Files:          ${Math.floor(random() * 40) + 3} new, ${Math.floor(random() * 90) + 10} changed, 18 412 unmodified`,
        `Added to the repository: ${(random() * 300 + 20).toFixed(1)} MiB`,
        `snapshot ${Math.floor(random() * 0xffffffff).toString(16).padStart(8, '0')} saved`,
        '',
      ].join('\n')
    case 'none':
      return ''
  }
}

const DURATIONS: Partial<Record<OutputKind, [number, number]>> = {
  artisan: [1_100, 2_600],
  'sitemap-fail': [44_000, 61_000],
  purge: [300, 900],
  logrotate: [180, 600],
  certbot: [2_200, 4_800],
  apt: [6_500, 19_000],
  'pg-backup': [61_000, 118_000],
  'pg-dump-fail': [210_000, 380_000],
  replication: [600, 1_400],
  fstrim: [5_400, 9_800],
  tmpfiles: [40, 120],
  dnf: [3_000, 11_000],
  sensors: [800, 1_900],
  'k8s-report': [95_000, 160_000],
  'k8s-backup-fail': [40_000, 70_000],
  'k8s-cleanup': [2_000, 6_000],
  'nginx-reload': [300, 700],
  restic: [30_000, 90_000],
  none: [200, 900],
}

export interface RunRecord extends Run {
  output: string
}

/** Builds a run history for every job, newest first. */
/** The latest scheduled start at or before `t`, in local time, or null for jobs without a fixed clock. */
export function slotBefore(job: JobSeed, t: number): number | null {
  if (job.at) {
    const d = new Date(t)
    d.setHours(job.at.h, job.at.m, 0, 0)
    if (d.getTime() > t) d.setDate(d.getDate() - 1)
    if (job.at.dow !== undefined) while (d.getDay() !== job.at.dow) d.setDate(d.getDate() - 1)
    return d.getTime()
  }
  if (job.offset !== undefined && job.every > 0) {
    const midnight = new Date(t)
    midnight.setHours(0, 0, 0, 0)
    const span = job.every * MIN
    const k = Math.floor((t - midnight.getTime() - job.offset * MIN) / span)
    return midnight.getTime() + job.offset * MIN + k * span
  }
  return null
}

export function buildRuns(now: Date, jobs: JobSeed[] = JOBS): Map<number, RunRecord[]> {
  const byJob = new Map<number, RunRecord[]>()
  let id = 10_000
  for (const job of jobs) {
    const random = rng(job.id * 7919)
    const runs: RunRecord[] = []
    if (job.every > 0) {
      const host = HOSTS.find((h) => h.id === job.host_id)!
      const offline = host.status === 'offline'
      // The newest run started a little before now (or before the host went offline).
      const end = now.getTime() - (offline ? host.last_seen_ago + 5 * MIN : 0)
      const span = job.every * MIN
      const firstAgo = Math.min(span * 0.6, 3 * HOUR) * (0.3 + random() * 0.7)
      const count = Math.min(30, Math.max(3, Math.floor((30 * DAY) / span)))
      // Runs sit on the schedule when it has a fixed clock; a missed job lost its latest slot.
      const missedSlot = job.status === 'missed' ? slotBefore(job, now.getTime() - (job.grace ?? 5) * MIN) : null
      const latestSlot = missedSlot !== null ? missedSlot - span : slotBefore(job, end)
      for (let i = 0; i < count; i++) {
        const base = latestSlot !== null ? latestSlot - i * span : end - firstAgo - i * span
        const started = new Date(base + Math.floor(random() * (latestSlot !== null ? 3_000 : 40_000)))
        let status: RunStatus = job.runSource === 'cron-log' ? 'unknown' : 'success'
        if (job.failures && i < job.failures) status = 'failed'
        if (job.status === 'running' && i === 0) status = 'running'
        if (job.id === 13 && i === 4) status = 'failed'
        const [min, max] = DURATIONS[job.output] ?? [0, 0]
        const duration = job.runSource === 'cron-log' ? null : Math.floor(min + random() * (max - min))
        const output = status === 'unknown' ? '' : outputFor(job.output, status === 'failed', started, random)
        runs.push({
          id: id++,
          job_id: job.id,
          source: job.runSource,
          started_at: started.toISOString(),
          ended_at: status === 'running' || duration === null ? null : new Date(started.getTime() + duration).toISOString(),
          duration_ms: status === 'running' ? null : duration,
          exit_code: status === 'failed' ? (job.output === 'pg-dump-fail' ? 2 : 1) : status === 'success' ? 0 : null,
          status,
          output_size: new TextEncoder().encode(output).length,
          output_truncated: false,
          output,
        })
      }
      if (job.status === 'missed') {
        // The expected run that never started, newest of all.
        const scheduled = new Date(missedSlot ?? now.getTime() - 40 * MIN).toISOString()
        runs.unshift({
          id: id++,
          job_id: job.id,
          source: job.runSource,
          started_at: scheduled,
          ended_at: null,
          duration_ms: null,
          exit_code: null,
          status: 'missed',
          scheduled_at: scheduled,
          output_size: 0,
          output_truncated: false,
          output: '',
        })
      }
    }
    byJob.set(job.id, runs)
  }
  // One long output, to show the truncation notice and the search.
  const artisan = byJob.get(1)?.[2]
  if (artisan) {
    const random = rng(42)
    const lines: string[] = []
    for (let i = 0; i < 160; i++) {
      const at = new Date(new Date(artisan.started_at).getTime() + i * 350)
      lines.push(outputFor('artisan', false, at, random).trimEnd())
    }
    artisan.output = `${lines.join('\n')}\n`
    artisan.output_size = 262_144
    artisan.output_truncated = true
  }
  return byJob
}

/** Next start times for a job: its schedule slots when it has a fixed clock, else its interval. */
export function nextRuns(job: JobSeed, runs: RunRecord[], now: Date, count = 5): string[] {
  if (job.every <= 0 || job.suspended) return []
  const host = HOSTS.find((h) => h.id === job.host_id)
  if (host?.status === 'offline') return []
  const last = runs.find((r) => r.status !== 'missed')
  const span = job.every * MIN
  const slot = slotBefore(job, now.getTime())
  let next = slot !== null ? slot + span : last ? new Date(last.started_at).getTime() + span : now.getTime() + span
  while (next <= now.getTime()) next += span
  return Array.from({ length: count }, (_, i) => new Date(next + i * span).toISOString())
}

export function jobKey(job: JobSeed) {
  return `${job.source}:${job.line ?? job.unit ?? job.id}`
}

export function toJob(job: JobSeed, runs: RunRecord[], now: Date): Job {
  const host = HOSTS.find((h) => h.id === job.host_id)!
  const last = runs.find((r) => r.status !== 'missed') ?? null
  const { output: _output, ...lastRun } = last ?? ({} as RunRecord)
  const trackable = job.trackable ?? job.type === 'cron'
  return {
    id: job.id,
    host_id: job.host_id,
    hostname: host.hostname,
    key: jobKey(job),
    label: job.label,
    type: job.type,
    source: job.source,
    line: job.line,
    user: job.user,
    schedule: job.schedule,
    timezone: job.timezone ?? host.timezone,
    command: job.command,
    unit: job.unit ?? null,
    service: job.service ?? null,
    description: job.description ?? null,
    status: job.status,
    last_run: last ? lastRun : null,
    next_run_at: nextRuns(job, runs, now, 1)[0] ?? null,
    full_tracking: job.full_tracking ?? false,
    full_tracking_pending: false,
    trackable,
    grace_minutes: job.grace ?? 5,
    muted: job.muted ?? false,
    suspended: job.suspended ?? false,
    container: job.container ?? null,
    image: job.image ?? null,
    prohibit_overlap: job.prohibit_overlap ?? false,
  }
}

export function buildAlerts(now: Date, runs: Map<number, RunRecord[]> = buildRuns(now)): Alert[] {
  const at = (ago: number) => new Date(now.getTime() - ago).toISOString()
  // Job alerts follow the runs they are about, so times and durations agree everywhere.
  const run = (jobId: number, index: number) => runs.get(jobId)?.[index]
  const when = (r: RunRecord | undefined, fallback: number) =>
    r ? (r.ended_at ?? new Date(new Date(r.scheduled_at ?? r.started_at).getTime() + 5 * MIN).toISOString()) : at(fallback)
  const took = (r: RunRecord | undefined) => {
    const ms = r?.duration_ms ?? 0
    const sec = Math.round(ms / 1000)
    return sec >= 60 ? `${Math.floor(sec / 60)} min ${sec % 60} s` : `${sec} s`
  }
  const vacuum = run(11, 0)
  const sitemap0 = run(2, 0)
  const sitemap1 = run(2, 1)
  const dump0 = run(13, 0)
  const dump3 = run(13, 3)
  const dump4 = run(13, 4)
  const list: (Omit<Alert, 'id' | 'title' | 'run_id'> & { run?: RunRecord })[] = [
    { kind: 'missed', host_id: 2, hostname: 'db-1', job_id: 11, job_label: 'vacuumdb', message: 'vacuumdb did not start at 04:00 (grace period 5 min).', created_at: when(vacuum, 2 * HOUR), resolved_at: null, run: vacuum },
    { kind: 'host_offline', host_id: 4, hostname: 'pi-garage', job_id: null, job_label: null, message: 'pi-garage stopped reporting 3 hours ago.', created_at: at(3 * HOUR + 7 * MIN), resolved_at: null },
    { kind: 'failure', host_id: 2, hostname: 'db-1', job_id: 13, job_label: 'pg-dump-s3.timer', message: `pg-dump-s3.service failed with exit status 2 after ${took(dump0)}.`, created_at: when(dump0, 6 * HOUR), resolved_at: null, run: dump0 },
    { kind: 'failure', host_id: 1, hostname: 'web-1', job_id: 2, job_label: 'sitemap-generate.sh', message: `sitemap-generate.sh exited with code 1 after ${took(sitemap0)}.`, created_at: when(sitemap0, 7 * HOUR), resolved_at: null, run: sitemap0 },
    { kind: 'failure', host_id: 1, hostname: 'web-1', job_id: 2, job_label: 'sitemap-generate.sh', message: `sitemap-generate.sh exited with code 1 after ${took(sitemap1)}.`, created_at: when(sitemap1, DAY + 7 * HOUR), resolved_at: null, run: sitemap1 },
    { kind: 'recovered', host_id: 2, hostname: 'db-1', job_id: 13, job_label: 'pg-dump-s3.timer', message: 'pg-dump-s3.service succeeded again.', created_at: when(dump3, 3 * DAY), resolved_at: null, run: dump3 },
    { kind: 'failure', host_id: 2, hostname: 'db-1', job_id: 13, job_label: 'pg-dump-s3.timer', message: `pg-dump-s3.service failed with exit status 2 after ${took(dump4)}.`, created_at: when(dump4, 4 * DAY), resolved_at: when(dump3, 3 * DAY), run: dump4 },
    { kind: 'host_offline', host_id: 3, hostname: 'backup-1', job_id: null, job_label: null, message: 'backup-1 stopped reporting for 14 minutes.', created_at: at(5 * DAY + 2 * HOUR), resolved_at: at(5 * DAY + 1 * HOUR + 46 * MIN) },
    { kind: 'recovered', host_id: 3, hostname: 'backup-1', job_id: null, job_label: null, message: 'backup-1 is reporting again.', created_at: at(5 * DAY + 1 * HOUR + 46 * MIN), resolved_at: null },
    { kind: 'missed', host_id: 1, hostname: 'web-1', job_id: 3, job_label: 'purge-cache.sh', message: 'purge-cache.sh did not start at 14:00 (grace period 5 min).', created_at: at(8 * DAY + 3 * HOUR), resolved_at: at(8 * DAY + 1 * HOUR) },
  ]
  list.sort((a, b) => b.created_at.localeCompare(a.created_at))
  const titles: Record<Alert['kind'], (subject: string) => string> = {
    failure: (subject) => `${subject} failed`,
    missed: (subject) => `${subject} missed a run`,
    host_offline: (subject) => `${subject} is offline`,
    recovered: (subject) => `${subject} recovered`,
    duration: (subject) => `${subject} is running long`,
    chain: (subject) => `${subject} didn't follow the job before it`,
    schedule_changed: (subject) => `Schedule of ${subject} changed`,
    disk_space: (subject) => `Disk space low on ${subject}`,
    duration_anomaly: (subject) => `${subject} took much longer than usual`,
    slo: (subject) => `Error budget of ${subject} running low`,
    freeze: (subject) => `${subject} ran during a freeze period`,
  }
  return list.map(({ run: source, ...alert }, index) => ({
    id: list.length - index,
    title: titles[alert.kind](alert.job_label ?? alert.hostname),
    run_id: source?.id ?? null,
    ...alert,
  }))
}

export const INITIAL_CHANNELS: Channel[] = [
  { id: 1, type: 'email', name: 'Ops team', config: { to: 'ops@example.com' }, events: ['failure', 'missed', 'host_offline', 'digest'], enabled: true, tags: ['backups', 'db'], exclude_tags: [] },
  { id: 2, type: 'discord', name: '#infra-alerts', config: { url: 'https://discord.com/api/webhooks/1311/x8Jd2QmZp4' }, events: ['failure', 'missed', 'host_offline', 'recovered'], enabled: true, tags: [], exclude_tags: ['backups', 'home'] },
  { id: 3, type: 'ntfy', name: 'Phone', config: { url: 'https://ntfy.sh', topic: 'acme-croncrow', token: '••••' }, events: ['host_offline'], enabled: false, tags: [], exclude_tags: [] },
]

/** Tags of the demo: a host's apply to all its jobs. */
export const INITIAL_HOST_TAGS: Record<number, string[]> = {
  1: ['prod', 'web'],
  2: ['db', 'prod'],
  3: ['backups', 'prod'],
  4: ['home'],
}

export const INITIAL_JOB_TAGS: Record<number, string[]> = {
  1: ['billing', 'shop'],
  2: ['seo', 'shop'],
  3: ['shop'],
  10: ['backups'],
  13: ['backups'],
  19: ['offsite'],
  23: ['sensors'],
  24: ['sensors'],
  902: ['billing'],
}

export function initialTokens(now: Date): EnrollmentToken[] {
  return [
    { id: 3, name: 'New web servers', token_prefix: 'ccen_Wm4d', created_at: new Date(now.getTime() - 2 * HOUR).toISOString(), expires_at: new Date(now.getTime() + 22 * HOUR).toISOString(), last_used_at: null, used_count: 0, uses: 5, revoked: false },
    { id: 2, name: 'Raspberry Pi', token_prefix: 'ccen_7Hq2', created_at: new Date(now.getTime() - 9 * DAY).toISOString(), expires_at: new Date(now.getTime() - 8 * DAY).toISOString(), last_used_at: new Date(now.getTime() - 9 * DAY + 25 * MIN).toISOString(), used_count: 1, uses: 1, revoked: false },
    { id: 1, name: 'Production servers', token_prefix: 'ccen_K3vP', created_at: new Date(now.getTime() - 21 * DAY).toISOString(), expires_at: null, last_used_at: new Date(now.getTime() - 20 * DAY).toISOString(), used_count: 3, uses: 10, revoked: true },
  ]
}

export const INITIAL_SETTINGS: Settings = {
  retention_days: 30,
  default_grace_minutes: 5,
  public_url: 'https://croncrow.example.com',
  smtp_configured: true,
  slow_factor: 0,
  digest_weekday: 1,
  digest_hour: 8,
  digest_timezone: 'UTC',
  digest_last_sent_at: null,
  audit_retention_days: 365,
  backup_interval_hours: 24,
  backup_keep: 3,
}

/** The setup token of the demo; a real server prints its own in the log at first start. */
export const DEMO_SETUP_TOKEN = 'cc-setup-demo-4f7a9c'

export const DEMO_ACCOUNT = { email: 'admin@example.com', password: 'correct-horse-battery' }
