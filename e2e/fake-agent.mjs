// Fake croncrow-agent for end-to-end tests: registers with an enrollment
// token, then reports a small inventory and a few runs through the agent
// API, exactly like the real agent does. No dependencies (Node 18+).
//
// CLI:    node e2e/fake-agent.mjs --server http://127.0.0.1:18080 --token ccen_... [--hostname e2e-web-1]
// Module: import { runFakeAgent } from '../e2e/fake-agent.mjs'
//
// It returns {"api_key", "agent_id", "hostname", "jobs": {...}}; the CLI
// prints the same without the API key (a live credential).

const API = '/api/agent/v1';

async function call(server, path, body, apiKey) {
  const res = await fetch(server + API + path, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(apiKey ? { Authorization: `Bearer ${apiKey}` } : {}),
    },
    body: JSON.stringify(body),
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${path}: HTTP ${res.status} ${text}`);
  return text ? JSON.parse(text) : null;
}

/** Jobs reported by the fake agent, by role. */
export const FAKE_JOBS = {
  backup: {
    key: 'e2ebackup0000001',
    type: 'cron',
    source: '/etc/cron.d/backup',
    line: 3,
    user: 'postgres',
    schedule: '30 3 * * *',
    command: '/usr/local/bin/backup-db.sh --all',
    trackable: true,
    full_tracking: true,
  },
  cleanup: {
    key: 'e2ecleanup000001',
    type: 'cron',
    source: '/var/spool/cron/crontabs/www-data',
    line: 1,
    user: 'www-data',
    schedule: '*/15 * * * *',
    command: 'php /var/www/app/artisan cache:prune',
    trackable: true,
    full_tracking: false,
  },
  certbot: {
    key: 'e2ecertbot000001',
    type: 'timer',
    source: 'certbot.timer',
    user: 'root',
    unit: 'certbot.timer',
    service: 'certbot.service',
    schedule: 'OnCalendar=*-*-* 00,12:00:00',
    command: '/usr/bin/certbot -q renew',
    description: 'Run certbot twice daily',
    trackable: false,
    full_tracking: false,
  },
  logrotate: {
    key: 'e2elogrotate0001',
    type: 'run-parts',
    source: '/etc/cron.daily',
    user: 'root',
    schedule: '@daily',
    command: '/etc/cron.daily/logrotate',
    trackable: false,
    full_tracking: false,
  },
};

/** Output of the failed backup run (with ANSI colours). */
export const BACKUP_OUTPUT =
  'Starting backup of 3 databases\n' +
  'dumping app ... \x1b[32mok\x1b[0m\n' +
  'dumping analytics ... \x1b[31mERROR\x1b[0m: could not write to /var/backups: No space left on device\n' +
  'backup failed after 2 of 3 databases\n';

export async function runFakeAgent({ server, token, hostname = 'e2e-web-1', now = new Date() }) {
  server = server.replace(/\/+$/, '');
  const host = {
    hostname,
    os: 'Debian GNU/Linux 13 (trixie)',
    kernel: '6.12.0-1-amd64',
    arch: 'amd64',
    timezone: 'Europe/Paris',
    agent_version: 'e2e',
    log_source: 'journal',
    allow_crontab_edits: true,
  };
  const reg = await call(server, '/register', { token, hostname, host });
  const key = reg.api_key;
  await call(server, '/heartbeat', { host, spool_size: 0 }, key);

  const next = new Date(now.getTime() + 3 * 3600 * 1000).toISOString();
  const jobs = Object.values(FAKE_JOBS).map((j) => (j.type === 'timer' ? { ...j, next_run_at: next } : j));
  await call(server, '/inventory', { host, jobs }, key);

  const at = (minutesAgo, seconds = 0) => new Date(now.getTime() - minutesAgo * 60000 + seconds * 1000).toISOString();
  const runs = [
    // backup: one success yesterday, one failure now (full tracking: exit code + output)
    { run_id: 'e2e-backup-1', job_key: FAKE_JOBS.backup.key, source: 'wrapper', started_at: at(24 * 60), ended_at: at(24 * 60, 42), exit_code: 0, output: 'Starting backup of 3 databases\nall done\n' },
    { run_id: 'e2e-backup-2', job_key: FAKE_JOBS.backup.key, source: 'wrapper', started_at: at(5), ended_at: at(5, 17), exit_code: 2, output: BACKUP_OUTPUT },
    // cleanup: start line from the cron log only
    { run_id: 'e2e-cleanup-1', job_key: FAKE_JOBS.cleanup.key, source: 'cron-log', started_at: at(15) },
    // certbot: successful systemd run with journal output
    { run_id: 'e2e-certbot-1', job_key: FAKE_JOBS.certbot.key, source: 'journal', started_at: at(60), ended_at: at(60, 4), exit_code: 0, output: 'Saving debug log to /var/log/letsencrypt/letsencrypt.log\nCert not yet due for renewal\n' },
  ];
  const events = await call(server, '/events', { runs }, key);
  return { api_key: key, agent_id: reg.agent_id, hostname, accepted: events.accepted, jobs: FAKE_JOBS };
}

function arg(name) {
  const i = process.argv.indexOf(`--${name}`);
  return i > 0 ? process.argv[i + 1] : undefined;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const server = arg('server') ?? process.env.CRONCROW_URL ?? 'http://127.0.0.1:18080';
  const token = arg('token') ?? process.env.CRONCROW_ENROLL_TOKEN;
  if (!token) {
    console.error('usage: node e2e/fake-agent.mjs --server URL --token ccen_...');
    process.exit(2);
  }
  runFakeAgent({ server, token, hostname: arg('hostname') })
    .then(({ api_key: _apiKey, ...rest }) => console.log(JSON.stringify({ api_key: '(not shown)', ...rest }, null, 2)))
    .catch((e) => {
      console.error(e.message);
      process.exit(1);
    });
}
