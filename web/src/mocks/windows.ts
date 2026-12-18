// Demo data of a Windows server: its agent reports the Task Scheduler.
import type { HostSeed, JobSeed } from './fixtures'

const DAY_MIN = 24 * 60

export const WINDOWS_HOSTS: HostSeed[] = [
  {
    id: 7,
    hostname: 'win-app-1',
    os: 'Windows Server 2022 Standard 21H2',
    kernel: '10.0.20348.2966',
    arch: 'amd64',
    timezone: 'Europe/Paris',
    agent_version: '0.5.0',
    log_source: 'task-scheduler',
    allow_crontab_edits: false,
    status: 'online',
    last_seen_ago: 20_000,
  },
]

export const WINDOWS_JOBS: JobSeed[] = [
  { id: 32, host_id: 7, label: 'Nightly database', type: 'schtask', source: '\\Backups\\Nightly database', line: null, user: 'SYSTEM', schedule: '30 2 * * *', command: '"C:\\Program Files\\Backup\\backup.exe" --all', description: 'Nightly database', every: DAY_MIN, at: { h: 2, m: 30 }, status: 'ok', runSource: 'task-scheduler', output: 'none', trackable: false },
  { id: 33, host_id: 7, label: 'Weekly sales', type: 'schtask', source: '\\Reports\\Weekly sales', line: null, user: 'CORP\\svc-reports', schedule: '0 8 * * 1', command: 'powershell.exe -File D:\\reports\\weekly.ps1', description: 'Weekly sales', every: 7 * DAY_MIN, at: { h: 8, m: 0, dow: 1 }, status: 'ok', runSource: 'task-scheduler', output: 'none', trackable: false, suspended: true },
  { id: 34, host_id: 7, label: 'Warm up IIS', type: 'schtask', source: '\\Warm up IIS', line: null, user: 'SYSTEM', schedule: 'At system startup', command: 'C:\\scripts\\warmup.cmd', description: 'Warm up IIS', every: 0, status: 'unknown', runSource: 'task-scheduler', output: 'none', trackable: false },
]
