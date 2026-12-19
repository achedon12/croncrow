// Agentless SSH hosts (docs/api.md#ssh-hosts, docs/ssh.md).
import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from './api'

export type SshHostStatus = 'new' | 'host_key_pending' | 'host_key_changed' | 'waiting' | 'error' | 'ok'

/** An SSH host. Its private key never leaves the server: only the public half is here. */
export interface SshHost {
  id: number
  hostname: string
  address: string
  port: number
  username: string
  /** The line to add to authorized_keys. */
  public_key: string
  key_fingerprint: string
  key_type: string
  interval_seconds: number
  /** The confirmed host key fingerprint, empty before. */
  host_key: string
  /** The host key the host presented, waiting for an admin. */
  pending_host_key: string
  status: SshHostStatus
  last_poll_at: string | null
  last_success_at: string | null
  last_error: string
  last_warning: string
  last_duration_ms: number | null
  created_at: string
  team_id?: number
}

export interface SshHostInput {
  address?: string
  port?: number
  username?: string
  private_key?: string
  generate_key?: boolean
  interval_seconds?: number
  /** The team of a new host. */
  team_id?: number
}

export interface SshTestResult {
  ok: boolean
  error?: string
  host: SshHost
}

/** Bounds of the poll interval, in seconds. */
export const SSH_INTERVAL = { min: 60, max: 3600, default: 300 }
/** Bounds of a pasted private key. */
export const SSH_KEY_MAX = 16 * 1024

export const sshApi = {
  list: () => request<{ items: SshHost[]; total: number }>('GET', '/api/ssh-hosts'),
  get: (id: number) => request<SshHost>('GET', `/api/ssh-hosts/${id}`),
  create: (body: SshHostInput) => request<SshHost>('POST', '/api/ssh-hosts', body),
  update: (id: number, body: SshHostInput) => request<SshHost>('PATCH', `/api/ssh-hosts/${id}`, body),
  confirmHostKey: (id: number, fingerprint: string) => request<SshHost>('POST', `/api/ssh-hosts/${id}/confirm-host-key`, { fingerprint }),
  test: (id: number) => request<SshTestResult>('POST', `/api/ssh-hosts/${id}/test`),
}

export const sshKeys = {
  all: ['ssh-hosts'] as const,
  host: (id: number) => ['ssh-hosts', id] as const,
}

/** The server answers 409 to every SSH route without CRONCROW_SECRET_KEY. */
export const isSshOff = (error: unknown) => error instanceof ApiError && error.status === 409

export const useSshHosts = (enabled = true) => useQuery({ queryKey: sshKeys.all, queryFn: sshApi.list, enabled })
export const useSshHost = (id: number, enabled = true) =>
  useQuery({ queryKey: sshKeys.host(id), queryFn: () => sshApi.get(id), enabled, refetchInterval: 30_000 })
