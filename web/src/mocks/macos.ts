// Demo data of a Mac mini and a FreeBSD NAS: the Mac's agent reports its
// launchd jobs, the NAS's its crontabs.
import type { HostSeed, JobSeed } from './fixtures'

const DAY_MIN = 24 * 60

export const BSD_HOSTS: HostSeed[] = [
  {
    id: 8,
    hostname: 'mac-mini',
    os: 'macOS 15.2',
    kernel: '24.2.0',
    arch: 'arm64',
    timezone: 'Europe/Paris',
    agent_version: '0.6.0',
    log_source: 'launchd',
    allow_crontab_edits: true,
    status: 'online',
    last_seen_ago: 15_000,
  },
  {
    id: 9,
    hostname: 'nas-1',
    os: 'FreeBSD 14.2-RELEASE',
    kernel: '14.2-RELEASE',
    arch: 'amd64',
    timezone: 'Europe/Paris',
    agent_version: '0.6.0',
    log_source: 'syslog',
    allow_crontab_edits: true,
    status: 'online',
    last_seen_ago: 35_000,
  },
]

export const BSD_JOBS: JobSeed[] = [
  { id: 35, host_id: 8, label: 'com.example.restic', type: 'launchd', source: '/Library/LaunchDaemons/com.example.restic.plist', line: null, user: 'root', schedule: '30 1 * * *', command: '/opt/homebrew/bin/restic backup /Users --exclude-caches', description: 'com.example.restic', every: DAY_MIN, at: { h: 1, m: 30 }, status: 'ok', runSource: 'launchd', output: 'restic', trackable: false },
  { id: 36, host_id: 8, label: 'com.example.photos-sync', type: 'launchd', source: '/Users/alice/Library/LaunchAgents/com.example.photos-sync.plist', line: null, user: 'alice', schedule: '@every 1h', command: '/Users/alice/bin/photos-sync.sh', description: 'com.example.photos-sync', every: 60, offset: 0, status: 'ok', runSource: 'launchd', output: 'none', trackable: false },
  { id: 37, host_id: 8, label: 'com.example.report', type: 'launchd', source: '/Library/LaunchDaemons/com.example.report.plist', line: null, user: 'root', schedule: '0 8,17 * * 1,5', command: '/opt/report/run', description: 'com.example.report', every: 7 * DAY_MIN, at: { h: 8, m: 0, dow: 1 }, status: 'ok', runSource: 'launchd', output: 'none', trackable: false, suspended: true },
  { id: 38, host_id: 9, label: 'periodic daily', type: 'cron', source: '/etc/crontab', line: 16, user: 'root', schedule: '1 3 * * *', command: 'periodic daily', every: DAY_MIN, at: { h: 3, m: 1 }, status: 'ok', runSource: 'cron-log', output: 'none' },
  { id: 39, host_id: 9, label: 'zfs-snapshot.sh', type: 'cron', source: '/var/cron/tabs/root', line: 4, user: 'root', schedule: '0 * * * *', command: '/root/bin/zfs-snapshot.sh tank/data', every: 60, offset: 0, status: 'ok', runSource: 'wrapper', output: 'none', full_tracking: true },
]
