// MSW handlers of agentless SSH hosts (docs/api.md#ssh-hosts): the hosts the
// server polls over SSH. Like the server, the mock never keeps a private key,
// only its (made up) public half and fingerprint.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Host, HostDetail } from '../lib/types'
import type { SshHost, SshHostInput, SshHostStatus } from '../lib/ssh'
import { SSH_INTERVAL, SSH_KEY_MAX } from '../lib/ssh'
import { normalizeTags, type MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

/** What the mock keeps: the API's fields, and the facts a poll reads. */
export interface MockSshHost extends Omit<SshHost, 'status'> {
  host_key_changed: boolean
  os: string
  kernel: string
  arch: string
  timezone: string
}

const MAX_HOSTS = 200
const MIN = 60_000
const HOSTNAME = /^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$/
const USERNAME = /^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$/
const IPV4 = /^\d{1,3}(\.\d{1,3}){3}$/

const error = (status: number, message: string) => HttpResponse.json({ error: message }, { status })

function randomBase64(bytes: number) {
  const data = new Uint8Array(bytes)
  crypto.getRandomValues(data)
  return btoa(String.fromCharCode(...data)).replace(/=+$/, '')
}

/** A made-up Ed25519 key: its public line and fingerprint. */
function newKey() {
  return {
    public_key: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI${randomBase64(32)} croncrow`,
    key_fingerprint: `SHA256:${randomBase64(32)}`,
    key_type: 'ssh-ed25519',
  }
}

export function sshStatus(h: MockSshHost): SshHostStatus {
  if (h.host_key_changed) return 'host_key_changed'
  if (!h.host_key && h.pending_host_key) return 'host_key_pending'
  if (!h.host_key && !h.last_error) return 'new'
  if (h.last_error) return 'error'
  return h.last_success_at ? 'ok' : 'waiting'
}

/** The seeded hosts: one waiting for its host key to be confirmed. */
export function sshHostSeed(now: Date): MockSshHost[] {
  const at = (ago: number) => new Date(now.getTime() - ago).toISOString()
  const pending = 'SHA256:q3HfLx0w8VnT2mGkYc5bR9pZs7DjU4eAoN1iWv6tKlE'
  return [
    {
      id: 701,
      hostname: '192.168.1.20',
      address: '192.168.1.20',
      port: 22,
      username: 'croncrow',
      public_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHk2r8Qm0p3sV7nZ1xWc4bJ9tLeYf6uDgA5oKiR2hNq croncrow',
      key_fingerprint: 'SHA256:9fK2mWq7Lp0xZr3VbN8cT5yHs1Gd4uJeA6oXiQw2RkM',
      key_type: 'ssh-ed25519',
      interval_seconds: 300,
      host_key: '',
      pending_host_key: pending,
      host_key_changed: false,
      last_poll_at: at(2 * MIN),
      last_success_at: null,
      last_error: `host key ${pending} waits for an admin’s confirmation`,
      last_warning: '',
      last_duration_ms: 84,
      created_at: at(12 * MIN),
      os: '',
      kernel: '',
      arch: '',
      timezone: 'UTC',
    },
  ]
}

export function sshHostHandlers(db: MockDb, authed: Wrap, adminOnly: Wrap) {
  const hosts = () => (db.state.sshHosts ??= sshHostSeed(db.now()))
  const find = (id: number) => hosts().find((h) => h.id === id)
  const view = (h: MockSshHost): SshHost => {
    const { host_key_changed: _changed, os: _os, kernel: _kernel, arch: _arch, timezone: _timezone, ...rest } = h
    return { ...rest, status: sshStatus(h) }
  }
  const hostView = (h: MockSshHost): Host => ({
    id: h.id,
    hostname: h.hostname,
    os: h.os,
    kernel: h.kernel,
    arch: h.arch,
    timezone: h.timezone,
    agent_version: '',
    log_source: h.last_success_at ? 'journal' : '',
    allow_crontab_edits: false,
    allow_run_now: false,
    status: h.last_success_at && !h.host_key_changed ? 'online' : 'offline',
    last_seen_at: h.last_success_at,
    job_count: 0,
    failing_count: 0,
    missed_count: 0,
    created_at: h.created_at,
    spool_size: 0,
    heartbeat_interval: h.interval_seconds,
    tags: [...(db.state.hostTags[h.id] ?? [])],
    ssh: true,
  })
  const id = (params: Record<string, string | readonly string[] | undefined>) => Number(params.id)

  /** Checks a body against the server's rules and applies it; a string is the error. */
  const apply = (body: SshHostInput, h: MockSshHost): string | null => {
    if (body.address !== undefined) h.address = String(body.address)
    if (body.port !== undefined) h.port = Number(body.port)
    if (body.username !== undefined) h.username = String(body.username)
    if (body.interval_seconds !== undefined) h.interval_seconds = Number(body.interval_seconds)
    if (h.address.startsWith('169.254.') || h.address.toLowerCase().startsWith('fe80:')) {
      return 'address: this address is refused (link-local, metadata, or by CRONCROW_NOTIFY_ALLOW_LOOPBACK / CRONCROW_NOTIFY_BLOCK_PRIVATE)'
    }
    if (!IPV4.test(h.address) && !h.address.includes(':') && !HOSTNAME.test(h.address)) return 'address: a host name or an IP address'
    if (!Number.isInteger(h.port) || h.port < 1 || h.port > 65535) return 'port: 1 to 65535'
    if (!USERNAME.test(h.username)) return 'username: 1 to 64 letters, digits, . _ or -'
    if (!Number.isInteger(h.interval_seconds) || h.interval_seconds < SSH_INTERVAL.min || h.interval_seconds > SSH_INTERVAL.max) {
      return `interval_seconds: ${SSH_INTERVAL.min} to ${SSH_INTERVAL.max}`
    }
    if (body.generate_key && body.private_key !== undefined) return 'give private_key or generate_key, not both'
    if (body.private_key !== undefined) {
      const text = String(body.private_key)
      if (text.length > SSH_KEY_MAX) return 'private_key: private key too long'
      if (!/^-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(text.trim())) return 'private_key: not a private key in OpenSSH or PEM format'
      if (/ENCRYPTED/.test(text)) return 'private_key: this private key is protected by a passphrase: paste a key without one (a dedicated key for Croncrow)'
    }
    if (body.generate_key || body.private_key !== undefined) Object.assign(h, newKey())
    else if (!h.public_key) return 'give private_key, or generate_key: true'
    return null
  }

  /** What the server's poll would find on a host once its key is confirmed. */
  const polled = (h: MockSshHost) => {
    const now = db.now().toISOString()
    Object.assign(h, {
      // The host's own name (uname -n) replaces its address.
      hostname: h.hostname === h.address ? (IPV4.test(h.address) ? 'nas-1' : h.address.split('.')[0]!) : h.hostname,
      os: h.os || 'Debian GNU/Linux 12 (bookworm)',
      kernel: h.kernel || '6.1.0-28-amd64',
      arch: h.arch || 'amd64',
      timezone: h.timezone === 'UTC' ? 'Europe/Paris' : h.timezone,
      last_poll_at: now,
      last_success_at: now,
      last_error: '',
      last_duration_ms: 1240,
    })
  }

  return [
    // Hosts polled over SSH are hosts: they join the list and the host pages.
    http.get('/api/hosts', authed(() => HttpResponse.json([...db.hosts(), ...hosts().map(hostView)]))),
    http.get(
      '/api/hosts/:id',
      authed(({ params }) => {
        const h = find(id(params))
        return h ? HttpResponse.json({ ...hostView(h), jobs: [] } satisfies HostDetail) : undefined
      }),
    ),
    http.patch(
      '/api/hosts/:id',
      authed(async ({ params, request }) => {
        const h = find(id(params))
        if (!h) return undefined
        const body = (await request.json()) as { tags?: unknown }
        if ('tags' in body) {
          const tags = normalizeTags(body.tags)
          if (typeof tags === 'string') return error(400, tags)
          db.setHostTags(h.id, tags)
        }
        return HttpResponse.json(hostView(h))
      }),
    ),
    http.delete(
      '/api/hosts/:id',
      authed(({ params }) => {
        if (!find(id(params))) return undefined
        db.state.sshHosts = hosts().filter((h) => h.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),

    http.get('/api/ssh-hosts', authed(() => HttpResponse.json({ items: hosts().map(view), total: hosts().length }))),
    http.post(
      '/api/ssh-hosts',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as SshHostInput
        if (hosts().length >= MAX_HOSTS) return error(409, `too many SSH hosts (at most ${MAX_HOSTS})`)
        if (body.address === undefined || body.username === undefined) return error(400, 'address and username are required')
        const now = db.now().toISOString()
        const h: MockSshHost = {
          id: db.nextId(),
          hostname: '',
          address: '',
          port: 22,
          username: '',
          public_key: '',
          key_fingerprint: '',
          key_type: '',
          interval_seconds: SSH_INTERVAL.default,
          host_key: '',
          pending_host_key: '',
          host_key_changed: false,
          last_poll_at: null,
          last_success_at: null,
          last_error: '',
          last_warning: '',
          last_duration_ms: null,
          created_at: now,
          os: '',
          kernel: '',
          arch: '',
          timezone: 'UTC',
        }
        const problem = apply(body, h)
        if (problem) return error(400, problem)
        h.hostname = h.address
        hosts().push(h)
        db.save()
        return HttpResponse.json(view(h), { status: 201 })
      }),
    ),
    http.get(
      '/api/ssh-hosts/:id',
      authed(({ params }) => {
        const h = find(id(params))
        return h ? HttpResponse.json(view(h)) : error(404, 'SSH host not found')
      }),
    ),
    http.patch(
      '/api/ssh-hosts/:id',
      adminOnly(async ({ params, request }) => {
        const h = find(id(params))
        if (!h) return error(404, 'SSH host not found')
        const next = structuredClone(h)
        const problem = apply((await request.json()) as SshHostInput, next)
        if (problem) return error(400, problem)
        if (next.address !== h.address || next.port !== h.port) Object.assign(next, { host_key: '', pending_host_key: '', host_key_changed: false })
        Object.assign(h, next)
        db.save()
        return HttpResponse.json(view(h))
      }),
    ),
    http.delete(
      '/api/ssh-hosts/:id',
      adminOnly(({ params }) => {
        if (!find(id(params))) return error(404, 'SSH host not found')
        db.state.sshHosts = hosts().filter((h) => h.id !== id(params))
        db.save()
        return new HttpResponse(null, { status: 204 })
      }),
    ),
    http.post(
      '/api/ssh-hosts/:id/confirm-host-key',
      adminOnly(async ({ params, request }) => {
        const h = find(id(params))
        if (!h) return error(404, 'SSH host not found')
        const { fingerprint } = (await request.json()) as { fingerprint?: string }
        if (!fingerprint || fingerprint.length > 100) return error(400, 'fingerprint: the SHA256:… fingerprint being confirmed')
        if (!h.pending_host_key || fingerprint !== h.pending_host_key) {
          return error(409, 'this is not the host key the host presented: test the connection again and compare')
        }
        Object.assign(h, { host_key: h.pending_host_key, pending_host_key: '', host_key_changed: false, last_error: '' })
        // The server polls the host right away.
        polled(h)
        db.save()
        return HttpResponse.json(view(h))
      }),
    ),
    http.post(
      '/api/ssh-hosts/:id/test',
      adminOnly(({ params }) => {
        const h = find(id(params))
        if (!h) return error(404, 'SSH host not found')
        if (h.host_key_changed) {
          return HttpResponse.json({ ok: false, error: `host key changed: the host now presents ${h.pending_host_key}; polling is stopped until an admin confirms it`, host: view(h) })
        }
        if (!h.host_key) {
          h.pending_host_key ||= `SHA256:${randomBase64(32)}`
          db.save()
          return HttpResponse.json({ ok: false, error: `host key ${h.pending_host_key} waits for an admin’s confirmation`, host: view(h) })
        }
        return HttpResponse.json({ ok: true, host: view(h) })
      }),
    ),
  ]
}
