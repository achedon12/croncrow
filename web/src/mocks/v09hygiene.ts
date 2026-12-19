// Crontab hygiene (0.9.0, docs/hygiene.md): the checks of the server
// (internal/hygiene) ported for the mock API, run on the demo's crontab
// lines and anacron entries, and the checks ignored per job.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { HygieneCheck, HygieneFinding, HygieneIgnore, HygieneList, Job, JobHygiene, TeamRole } from '../lib/types'
import { HYGIENE_CHECKS, isHygieneCheck, isHygieneSeverity } from '../lib/hygiene'
import type { MockDb } from './db'
import type { JobSeed } from './fixtures'
import { cronMatcher, lintSchedule, offset } from './lint'
import { sessionTeams } from './v07teams'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const DAY_MIN = 24 * 60
const RANK: Record<TeamRole, number> = { viewer: 1, editor: 2, admin: 3 }

/** backup-1's dump crontab and root's crontab: a few classic mistakes for the demo. */
export const HYGIENE_JOBS: JobSeed[] = [
  { id: 43, host_id: 3, label: 'mysqldump', type: 'cron', source: '/etc/cron.d/dumps', line: 4, user: 'root', schedule: '30 2 * * *', command: 'mysqldump --all-databases | gzip > /srv/dumps/all-$(date +%F).sql.gz', every: DAY_MIN, at: { h: 2, m: 30 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 44, host_id: 3, label: 'logrotate', type: 'cron', source: '/etc/cron.d/dumps', line: 6, user: 'root', schedule: '15 4 * * *', command: 'logrotate /etc/logrotate.d/dumps.conf >/dev/null 2>&1', every: DAY_MIN, at: { h: 4, m: 15 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 45, host_id: 3, label: 'sync.sh', type: 'cron', source: '/var/spool/cron/root', line: 3, user: 'root', schedule: '0 1 * * *', command: 'cd /home/alice/photos && ./sync.sh >> /home/alice/sync.log 2>&1', every: DAY_MIN, at: { h: 1, m: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
  { id: 46, host_id: 3, label: 'month-end-report', type: 'cron', source: '/etc/cron.d/dumps', line: 8, user: 'root', schedule: '0 23 31 * *', command: '/usr/local/bin/month-end-report', every: 30 * DAY_MIN, at: { h: 23, m: 0 }, status: 'unknown', runSource: 'cron-log', output: 'none' },
]

/** The hosts whose agent reports the crontab's environment (none of their crontabs sets a PATH); the others are older. */
const ENV_HOSTS = new Set([1, 3, 6])

// --- a small reading of the shell syntax (internal/hygiene/shell.go) ---

interface Redirect {
  fd: number // -1: both (&>)
  op: string
  target: string
  start: number
  end: number
}
interface Simple {
  words: string[]
  redirects: Redirect[]
}

const BOTH = -1
const digits = (s: string) => /^[0-9]+$/.test(s)

function readQuoted(cmd: string, i: number): [string, number] {
  const c = cmd[i]
  if (c === "'") {
    const end = cmd.indexOf("'", i + 1)
    return end < 0 ? [cmd.slice(i + 1), cmd.length] : [cmd.slice(i + 1, end), end + 1]
  }
  if (c === '"') {
    let out = ''
    let j = i + 1
    for (; j < cmd.length && cmd[j] !== '"'; j++) {
      if (cmd[j] === '\\' && j + 1 < cmd.length && '"\\$`'.includes(cmd[j + 1]!)) j++
      out += cmd[j]
    }
    return [out, Math.min(j + 1, cmd.length)]
  }
  if (c === '`') {
    const end = cmd.indexOf('`', i + 1)
    return end < 0 ? [cmd.slice(i), cmd.length] : [cmd.slice(i, end + 1), end + 1]
  }
  let depth = 0
  for (let j = i + 1; j < cmd.length; j++) {
    if (cmd[j] === '(') depth++
    if (cmd[j] === ')') depth--
    if (depth === 0) return [cmd.slice(i, j + 1), j + 1]
  }
  return [cmd.slice(i), cmd.length]
}

const quoteStart = (cmd: string, i: number) => "'\"`".includes(cmd[i]!) || (cmd[i] === '$' && cmd[i + 1] === '(')

function readTarget(cmd: string, i: number): [string, number] {
  while (cmd[i] === ' ' || cmd[i] === '\t') i++
  let out = ''
  while (i < cmd.length) {
    const c = cmd[i]!
    if (c === '\\' && i + 1 < cmd.length) {
      out += cmd[i + 1]
      i += 2
    } else if (quoteStart(cmd, i)) {
      const [s, n] = readQuoted(cmd, i)
      out += s
      i = n
    } else if (' \t;&|()<>\n'.includes(c)) {
      return [out, i]
    } else {
      out += c
      i++
    }
  }
  return [out, i]
}

function parseCommand(cmd: string): Simple[] {
  const out: Simple[] = []
  let cur: Simple = { words: [], redirects: [] }
  let word = ''
  let inWord = false
  let quoted = false
  let wordStart = 0
  const flushWord = () => {
    if (inWord) cur.words.push(word)
    word = ''
    inWord = false
    quoted = false
  }
  const flush = () => {
    flushWord()
    if (cur.words.length || cur.redirects.length) out.push(cur)
    cur = { words: [], redirects: [] }
  }
  const startWord = (i: number) => {
    if (!inWord) {
      inWord = true
      wordStart = i
    }
  }
  let i = 0
  while (i < cmd.length) {
    const c = cmd[i]!
    if (c === '\\') {
      startWord(i)
      if (i + 1 < cmd.length) word += cmd[i + 1]
      i += 2
    } else if (quoteStart(cmd, i)) {
      startWord(i)
      const [s, n] = readQuoted(cmd, i)
      word += s
      quoted = quoted || c === "'" || c === '"'
      i = n
    } else if (c === ' ' || c === '\t') {
      flushWord()
      i++
    } else if (';|()\n'.includes(c)) {
      flush()
      i++
    } else if (c === '&' && cmd[i + 1] === '>') {
      flushWord()
      let op = '>'
      let n = i + 2
      if (cmd[n] === '>') {
        op = '>>'
        n++
      }
      const [target, end] = readTarget(cmd, n)
      cur.redirects.push({ fd: BOTH, op, target, start: i, end })
      i = end
    } else if (c === '&') {
      flush()
      i++
      if (cmd[i] === '&') i++
    } else if (c === '>' || c === '<') {
      let fd = c === '<' ? 0 : 1
      let start = i
      if (inWord && !quoted && digits(word)) {
        fd = Number(word)
        start = wordStart
        word = ''
        inWord = false
      } else {
        flushWord()
      }
      let op: string = c
      let n = i + 1
      if (c === '>' && cmd[n] === '>') [op, n] = ['>>', n + 1]
      else if (cmd[n] === '&') [op, n] = [c + '&', n + 1]
      else if (c === '>' && cmd[n] === '|') n++
      else if (c === '<' && cmd[n] === '<') [op, n] = ['<<', n + 1]
      const [target, end] = readTarget(cmd, n)
      cur.redirects.push({ fd, op, target, start, end })
      i = end
    } else {
      startWord(i)
      word += c
      i++
    }
  }
  flush()
  return out
}

const KEYWORDS = new Set(['if', 'then', 'else', 'elif', 'do', 'while', 'until', '!', '{', 'time', 'exec'])
const WRAPPERS: Record<string, { args: number; values: string[] }> = {
  sudo: { args: 0, values: ['-u', '-g', '-C', '-h', '-p'] },
  nice: { args: 0, values: ['-n'] },
  ionice: { args: 0, values: ['-c', '-n', '-p'] },
  nohup: { args: 0, values: [] },
  timeout: { args: 1, values: ['-s', '-k'] },
  flock: { args: 1, values: ['-w', '-E'] },
  env: { args: 0, values: [] },
  chronic: { args: 0, values: [] },
  setsid: { args: 0, values: [] },
  stdbuf: { args: 0, values: ['-i', '-o', '-e'] },
  'run-one': { args: 0, values: [] },
  lckdo: { args: 1, values: ['-W'] },
  setlock: { args: 1, values: [] },
}
const base = (p: string) => p.slice(p.lastIndexOf('/') + 1)
const isAssignment = (w: string) => /^[A-Za-z_][A-Za-z0-9_]*=/.test(w)

function programs(s: Simple): string[] {
  const out: string[] = []
  let w = s.words
  while (w.length) {
    while (w.length && (KEYWORDS.has(w[0]!) || isAssignment(w[0]!))) w = w.slice(1)
    if (!w.length) break
    out.push(w[0]!)
    const wr = WRAPPERS[base(w[0]!)]
    if (!wr) break
    w = w.slice(1)
    while (w.length && w[0]!.startsWith('-')) w = w.slice(wr.values.includes(w[0]!) && w.length > 1 ? 2 : 1)
    w = w.slice(wr.args)
  }
  return out
}

function stderrDiscarded(s: Simple): [boolean, Redirect[]] {
  const dest = new Map<number, string>([
    [1, '&1'],
    [2, '&2'],
  ])
  const nulls: Redirect[] = []
  for (const r of s.redirects) {
    if (r.op === '>&' && digits(r.target)) dest.set(r.fd, dest.get(Number(r.target)) ?? `&${r.target}`)
    else if (r.op === '>&' && r.target === '-') dest.set(r.fd, '/dev/null')
    else if ((r.op === '>&' && r.fd === 1) || r.fd === BOTH) {
      dest.set(1, r.target)
      dest.set(2, r.target)
    } else if (r.op === '>' || r.op === '>>') dest.set(r.fd, r.target)
    else continue
    if (r.target === '/dev/null') nulls.push(r)
  }
  return [dest.get(2) === '/dev/null', nulls]
}

// --- the checks (internal/hygiene/hygiene.go) ---

type Finding = Pick<HygieneFinding, 'check' | 'severity' | 'code' | 'params' | 'fix' | 'fix_kind'>

const systemCrontab = (source: string) => source === '/etc/crontab' || source.startsWith('/etc/cron.d/')

function fixOf(job: Job, schedule: string, user: string, command: string, changed: boolean): Pick<Finding, 'fix' | 'fix_kind'> {
  if (job.full_tracking || job.type !== 'cron') return changed ? { fix: command, fix_kind: 'command' } : {}
  const who = user || job.user
  return { fix: systemCrontab(job.source) ? `${schedule} ${who} ${command}` : `${schedule} ${command}`, fix_kind: 'line' }
}

function checkPercent(job: Job): Finding | null {
  const cmd = job.command
  let head = -1
  for (let i = 0; i < cmd.length; i++) {
    if (cmd[i] === '\\') i++
    else if (cmd[i] === '%') {
      head = i
      break
    }
  }
  if (head < 0) return null
  let fixed = ''
  for (let i = 0; i < cmd.length; i++) {
    if (cmd[i] === '\\' && i + 1 < cmd.length) {
      fixed += cmd[i]! + cmd[i + 1]!
      i++
      continue
    }
    if (cmd[i] === '%') fixed += '\\'
    fixed += cmd[i]
  }
  return { check: 'percent', severity: 'error', code: 'percent', params: { runs: cmd.slice(0, head).trim(), input: cmd.slice(head + 1) }, ...fixOf(job, job.schedule, '', fixed, true) }
}

const EXEMPT = new Set(['test', '[', '[[', 'command', 'which', 'type', 'hash', 'pgrep', 'pidof', 'pkill', 'kill', 'killall', 'mountpoint', 'id', 'getent', 'true'])

function logFile(job: Job, prog: string): string {
  const name = base(prog).replace(/\.[^.]*$/, '').replace(/[^A-Za-z0-9_-]/g, '').slice(0, 40) || `job-${job.id}`
  return !job.user || job.user === 'root' ? `/var/log/cron-${name}.log` : `$HOME/cron-${name}.log`
}

function checkOutput(job: Job, simples: Simple[]): Finding | null {
  if (job.full_tracking) return null
  for (const s of simples) {
    const progs = programs(s)
    const prog = progs[progs.length - 1] ?? ''
    if (EXEMPT.has(base(prog))) continue
    const [discarded, nulls] = stderrDiscarded(s)
    if (!discarded) continue
    const log = logFile(job, prog)
    let cmd = job.command
    for (const r of [...nulls].reverse()) {
      let repl = `>>${log}`
      if (r.fd === BOTH || r.op === '>&') repl += ' 2>&1'
      else if (r.fd !== 1) repl = `${r.fd}${repl}`
      cmd = cmd.slice(0, r.start) + repl + cmd.slice(r.end)
    }
    const bashism = s.redirects.some((r) => r.fd === BOTH)
    return {
      check: 'output_discarded',
      severity: 'warning',
      code: 'devnull',
      params: { program: prog, log, bashism, trackable: job.type === 'cron' },
      ...(nulls.length ? fixOf(job, job.schedule, '', cmd, true) : {}),
    }
  }
  return null
}

const DEFAULT_PATH = '/usr/bin:/bin'
const SUGGESTED_PATH = '/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin'
const OUT_OF_PATH = new Map<string, string>([
  ...'service iptables ip6tables iptables-save iptables-restore nft ufw logrotate ntpdate reboot shutdown poweroff halt useradd userdel usermod groupadd chpasswd nginx apache2ctl apachectl a2ensite a2dissite fail2ban-client cryptsetup fsck fstrim sysctl modprobe smartctl hdparm zfs zpool ifconfig route ifup ifdown tcpdump ldconfig update-grub dpkg-reconfigure runuser chroot postfix postqueue postsuper postmap sendmail exim rndc ethtool mdadm lvcreate lvremove lvs vgs pvs blkid swapon swapoff e2fsck tune2fs parted visudo logwatch needrestart aa-status'
    .split(' ')
    .map((n) => [n, '/usr/sbin'] as [string, string]),
  ...'node npm npx yarn pnpm composer wp drush pm2 deno bun cargo go aws gcloud kubectl helm terraform docker-compose'.split(' ').map((n) => [n, '/usr/local/bin'] as [string, string]),
])

function checkPath(simples: Simple[]): Finding | null {
  const names: string[] = []
  const dirs: string[] = []
  for (const s of simples) {
    for (const p of programs(s)) {
      const dir = OUT_OF_PATH.get(p)
      if (!dir || names.includes(p)) continue
      names.push(p)
      if (!dirs.includes(dir)) dirs.push(dir)
    }
  }
  if (!names.length) return null
  return { check: 'path', severity: 'warning', code: 'path', params: { programs: names, dirs, path: DEFAULT_PATH }, fix: `PATH=${SUGGESTED_PATH}`, fix_kind: 'env' }
}

const LOCKS = new Set(['flock', 'lockrun', 'run-one', 'lckdo', 'setlock', 'solo'])

function checkOverlap(job: Job, simples: Simple[], now: Date, median?: number): Finding | null {
  if (!median) return null
  if (simples.some((s) => s.words.some((w) => LOCKS.has(base(w))))) return null
  const w = lintSchedule(job.schedule, job.timezone, now, median).find((x) => x.code === 'overlap')
  if (!w) return null
  const { code: _code, ...params } = w as unknown as Record<string, unknown>
  const lock = `/tmp/croncrow-job-${job.id}.lock`
  return { check: 'overlap', severity: 'warning', code: 'overlap', params: { ...params, lock }, ...fixOf(job, job.schedule, '', `flock -n ${lock} ${job.command}`, true) }
}

const PRIVILEGED = new Set(['systemctl', 'apt', 'apt-get', 'dnf', 'yum', 'zypper', 'docker', 'podman', 'chown', 'chgrp', 'mount', 'umount', 'journalctl', 'certbot', 'crontab', 'passwd', 'setfacl', 'su', 'sudo', 'runuser'])
const NEUTRAL = ['/usr/bin/', '/bin/', '/tmp/', '/var/tmp/', '/dev/null', '/dev/stdout', '/dev/stderr']

function switchedUser(s: Simple): string {
  const w = s.words
  if (w.length < 2) return ''
  const name = base(w[0]!)
  if (name === 'sudo' || name === 'runuser') {
    for (let i = 1; i < w.length; i++) {
      if ((w[i] === '-u' || w[i] === '-l') && i + 1 < w.length) return w[i + 1]!
      if (w[i]!.startsWith('--user=')) return w[i]!.slice(7)
      if (w[i]!.length > 2 && w[i]!.startsWith('-u')) return w[i]!.slice(2)
      if (!w[i]!.startsWith('-')) return ''
    }
  } else if (name === 'su') {
    for (let i = 1; i < w.length; i++) {
      if (['-s', '-g', '--shell'].includes(w[i]!)) i++
      else if (!w[i]!.startsWith('-')) return w[i]!
    }
  }
  return ''
}

function areaUser(p: string): string {
  if (NEUTRAL.some((n) => p.startsWith(n) || p === n.replace(/\/$/, ''))) return ''
  const home = /^\/home\/([^/]+)/.exec(p)
  if (home) return home[1]!
  if (p.startsWith('/var/www/') || p.startsWith('/srv/www/') || p === '/var/www') return 'www-data'
  return '-'
}

function checkRoot(job: Job, simples: Simple[]): Finding | null {
  if (job.user !== 'root' || !simples.length) return null
  let user = ''
  let code = ''
  const agree = (u: string) => {
    if (!u || u === 'root' || u === '-' || (user && u !== user)) return false
    user = u
    return true
  }
  for (const s of simples) {
    const switched = switchedUser(s)
    if (switched) {
      if (!agree(switched)) return null
      code = 'switches_user'
      continue
    }
    if (programs(s).some((p) => PRIVILEGED.has(base(p)) || OUT_OF_PATH.get(base(p)) === '/usr/sbin')) return null
    for (const p of [...s.words, ...s.redirects.map((r) => r.target)]) {
      if (!p.startsWith('/')) continue
      const u = areaUser(p)
      if (!u) continue
      if (!agree(u)) return null
      if (!code) code = u === 'www-data' ? 'www' : 'home'
    }
  }
  if (!user) return null
  return {
    check: 'root_user',
    severity: 'info',
    code,
    params: { user, system: systemCrontab(job.source), anacron: job.type === 'anacron' },
    ...fixOf(job, job.schedule, user, job.command, false),
  }
}

function checkSchedule(job: Job, now: Date): Finding | null {
  if (job.schedule.trim().toLowerCase() === '@reboot') return null
  if (!cronMatcher(job.schedule)) return { check: 'schedule', severity: 'error', code: 'invalid', params: { schedule: job.schedule } }
  for (const w of lintSchedule(job.schedule, job.timezone, now)) {
    const { code, ...params } = w as unknown as Record<string, unknown> & { code: string }
    if (code === 'date_never') return { check: 'schedule', severity: 'error', code, params }
    if (code === 'date_leap_year') return { check: 'schedule', severity: 'warning', code, params }
    if (code === 'date_skips_months') {
      const fields = job.schedule.trim().split(/\s+/)
      const fix =
        fields.length === 5 && fields[2] === '31' && fields[3] === '*'
          ? fixOf(job, [fields[0], fields[1], '28-31', '*', fields[4]].join(' '), '', `[ "$(date -d tomorrow +\\%d)" = 01 ] && ${job.command}`, true)
          : {}
      return { check: 'schedule', severity: 'info', code, params, ...fix }
    }
  }
  return null
}

const MACRO_FIELDS: Record<string, string> = {
  '@hourly': '0 * * * *',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@weekly': '0 0 * * 0',
  '@monthly': '0 0 1 * *',
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
}

function spreadMinute(id: number): number {
  const free: number[] = []
  for (let m = 1; m < 60; m++) if (m % 5) free.push(m)
  return free[Math.abs(id) % free.length]!
}

function sameMinute(job: Job, count: number, at: Date): Finding {
  const time = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false, timeZone: job.timezone || 'UTC' }).format(at)
  const out: Finding = { check: 'same_minute', severity: 'info', code: 'same_minute', params: { count, at: at.toISOString().replace(/\.\d{3}Z$/, 'Z'), time } }
  const fields = (MACRO_FIELDS[job.schedule.toLowerCase()] ?? job.schedule).trim().split(/\s+/)
  if (fields.length !== 5 || !digits(fields[0]!)) return out
  const minute = spreadMinute(job.id)
  out.params.minute = minute
  fields[0] = String(minute)
  const fix = fixOf(job, fields.join(' '), '', job.command, false)
  return { ...out, ...(fix.fix ? fix : { fix: fields.join(' '), fix_kind: 'schedule' as const }) }
}

/** The starts of a cron job over the next day (the zone's offset of now: the demo has no DST change in a day to care about). */
function nextDay(job: Job, now: Date): number[] {
  const matches = cronMatcher(job.schedule)
  if (!matches) return []
  const zone = offset(now.getTime(), job.timezone || 'UTC') * 60_000
  const start = Math.ceil(now.getTime() / 60_000) * 60_000
  const out: number[] = []
  for (let m = 0; m < DAY_MIN; m++) {
    const t = start + m * 60_000
    if (matches(new Date(t + zone))) out.push(t)
  }
  return out
}

/** The findings of the jobs the session sees, and the jobs whose PATH could not be checked. */
function scan(db: MockDb, visible: (j: Job) => boolean) {
  const now = db.now()
  const jobs = db.jobs().filter((j) => (j.type === 'cron' || j.type === 'anacron') && !j.removed && visible(j))
  const items: HygieneFinding[] = []
  const skipped = new Map<number, HygieneCheck[]>()
  const view = (j: Job, f: Finding): HygieneFinding => ({
    job_id: j.id,
    job_label: j.label,
    host_id: j.host_id,
    hostname: j.hostname,
    team_id: j.team_id ?? 1,
    type: j.type,
    source: j.source,
    line: j.line ?? 0,
    user: j.user,
    schedule: j.schedule,
    command: j.command,
    full_tracking: j.full_tracking,
    ignored: null,
    ...f,
  })
  const starts = new Map<number, Map<number, number[]>>()
  for (const j of jobs) {
    const simples = parseCommand(j.command)
    const cron = j.type === 'cron'
    const envKnown = ENV_HOSTS.has(j.host_id)
    const durations = db
      .runsOf(j.id)
      .filter((r) => r.duration_ms != null && r.status !== 'running' && r.status !== 'missed')
      .slice(0, 20)
      .map((r) => r.duration_ms!)
      .sort((a, b) => a - b)
    const mid = Math.floor(durations.length / 2)
    const median = durations.length >= 5 ? (durations.length % 2 ? durations[mid] : Math.round((durations[mid - 1]! + durations[mid]!) / 2)) : undefined
    const found = [
      cron ? checkPercent(j) : null,
      cron ? checkSchedule(j, now) : null,
      checkOutput(j, simples),
      cron && envKnown ? checkPath(simples) : null,
      cron ? checkOverlap(j, simples, now, median) : null,
      checkRoot(j, simples),
    ]
    for (const f of found) if (f) items.push(view(j, f))
    if (cron && !envKnown) skipped.set(j.id, ['path'])
    if (!cron) continue
    // The starts of the next day, for the same-minute check (frequent jobs left out).
    const runs = nextDay(j, now)
    if (!runs.length || runs.some((t, i) => i > 0 && t - runs[i - 1]! < 10 * 60_000)) continue
    const byMinute = starts.get(j.host_id) ?? new Map<number, number[]>()
    for (const t of runs.filter((t) => t < now.getTime() + DAY_MIN * 60_000)) byMinute.set(t, [...(byMinute.get(t) ?? []), j.id])
    starts.set(j.host_id, byMinute)
  }
  for (const byMinute of starts.values()) {
    const best = new Map<number, [number, number]>()
    for (const [t, ids] of [...byMinute.entries()].sort((a, b) => a[0] - b[0])) {
      if (ids.length < 5) continue
      for (const id of ids) if (!best.has(id) || ids.length > best.get(id)![1]) best.set(id, [t, ids.length])
    }
    for (const [id, [t, count]] of best) {
      const j = jobs.find((x) => x.id === id)!
      items.push(view(j, sameMinute(j, count, new Date(t))))
    }
  }
  return { items, skipped, jobs: jobs.length }
}

const RANK_SEVERITY = { error: 0, warning: 1, info: 2 }
const sortItems = (items: HygieneFinding[]) =>
  items.sort(
    (a, b) =>
      RANK_SEVERITY[a.severity] - RANK_SEVERITY[b.severity] ||
      HYGIENE_CHECKS.indexOf(a.check) - HYGIENE_CHECKS.indexOf(b.check) ||
      a.hostname.localeCompare(b.hostname) ||
      a.job_id - b.job_id,
  )

export function hygieneHandlers(db: MockDb, authed: Wrap) {
  const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })
  const role = (team: number) => sessionTeams(db).find((t) => t.id === team)?.role
  const teamOf = (j: Job) => j.team_id ?? 1
  const ignores = () => (db.state.hygieneIgnores ??= {})
  const withIgnores = (items: HygieneFinding[]) => items.map((it) => ({ ...it, ignored: ignores()[it.job_id]?.[it.check] ?? null }))
  /** The job of the request for a role: 404 when not seen, 403 below it. */
  const jobFor = (id: number, need: TeamRole): Job | Response => {
    const job = db.jobs().find((j) => j.id === id && !j.removed)
    if (!job || !role(teamOf(job))) return error(404, 'job not found')
    if (RANK[role(teamOf(job))!] < RANK[need]) return error(403, 'your role in this team does not allow this')
    return job
  }

  return [
    http.get(
      '/api/hygiene',
      authed(({ request }) => {
        const q = new URL(request.url).searchParams
        const host = q.get('host') ? Number(q.get('host')) : 0
        if (q.get('host') && !(Number.isInteger(host) && host > 0)) return error(400, 'host must be a host id')
        const check = q.get('check') || null
        const severity = q.get('severity') || null
        if (check && !isHygieneCheck(check)) return error(400, 'unknown check')
        if (severity && !isHygieneSeverity(severity)) return error(400, 'severity must be info, warning or error')
        const withIgnored = ['1', 'true'].includes(q.get('include_ignored') ?? '')
        const result = scan(db, (j) => !!role(teamOf(j)))
        const all = sortItems(withIgnores(result.items))
        const out: HygieneList = { items: [], total: 0, ignored: 0, truncated: false, by_check: {}, by_severity: {}, by_host: [], jobs: result.jobs, skipped: {} }
        if (result.skipped.size) out.skipped.path = result.skipped.size
        const hosts = new Map<number, { host_id: number; hostname: string; count: number }>()
        for (const it of all) {
          if (!it.ignored) {
            out.by_check[it.check] = (out.by_check[it.check] ?? 0) + 1
            out.by_severity[it.severity] = (out.by_severity[it.severity] ?? 0) + 1
            const h = hosts.get(it.host_id) ?? { host_id: it.host_id, hostname: it.hostname, count: 0 }
            h.count++
            hosts.set(it.host_id, h)
          }
          if ((host && it.host_id !== host) || (check && it.check !== check) || (severity && it.severity !== severity)) continue
          if (it.ignored) {
            out.ignored++
            if (!withIgnored) continue
          }
          out.total++
          out.items.push(it)
        }
        out.by_host = [...hosts.values()].sort((a, b) => b.count - a.count || a.hostname.localeCompare(b.hostname))
        return HttpResponse.json(out)
      }),
    ),
    http.get(
      '/api/jobs/:id/hygiene',
      authed(({ params }) => {
        const job = jobFor(Number(params.id), 'viewer')
        if (job instanceof Response) return job
        const out: JobHygiene = { checked: job.type === 'cron' || job.type === 'anacron', items: [], skipped: [] }
        if (out.checked) {
          const result = scan(db, (j) => !!role(teamOf(j)))
          out.items = sortItems(withIgnores(result.items.filter((it) => it.job_id === job.id)))
          out.skipped = result.skipped.get(job.id) ?? []
        }
        return HttpResponse.json(out)
      }),
    ),
    http.post(
      '/api/jobs/:id/hygiene/:check/ignore',
      authed(async ({ params, request }) => {
        const job = jobFor(Number(params.id), 'editor')
        if (job instanceof Response) return job
        const check = String(params.check)
        if (!isHygieneCheck(check)) return error(404, 'unknown check')
        const body = (await request.json().catch(() => ({}))) as { note?: string }
        const note = (body.note ?? '').trim()
        if ([...note].length > 500) return error(400, 'note must be at most 500 characters')
        const ignore: HygieneIgnore = { note, actor: db.state.email || db.state.users[0]?.email || 'admin@example.com', at: db.now().toISOString() }
        ignores()[job.id] = { ...ignores()[job.id], [check]: ignore }
        db.record('job.hygiene_ignore', 'job', job.id, job.label, [`check: ${check}`, ...(note ? [`note: ${note}`] : [])].join('\n'))
        db.save()
        return HttpResponse.json(ignore)
      }),
    ),
    http.delete(
      '/api/jobs/:id/hygiene/:check/ignore',
      authed(({ params }) => {
        const job = jobFor(Number(params.id), 'editor')
        if (job instanceof Response) return job
        const check = String(params.check)
        if (!isHygieneCheck(check)) return error(404, 'unknown check')
        const mine = ignores()[job.id]
        if (!mine?.[check]) return error(404, 'this check is not ignored for this job')
        const { [check]: _gone, ...rest } = mine
        ignores()[job.id] = rest
        db.record('job.hygiene_unignore', 'job', job.id, job.label, `check: ${check}`)
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
  ]
}
