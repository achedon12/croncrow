// Gitea and Forgejo Actions: repositories whose scheduled workflows are
// monitored (docs/api.md#gitea-and-forgejo-repositories, docs/gitea-actions.md).
import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from './api'
import type { ApprovalHeld } from './types'

export type GiteaRepoStatus = 'new' | 'ok' | 'error'
export type GiteaFlavour = 'gitea' | 'forgejo'

/** A repository. Its token never leaves the server: only a hint of it is here. */
export interface GiteaRepo {
  id: number
  /** The forge it lives on, such as https://codeberg.org. */
  base_url: string
  flavour: GiteaFlavour
  owner: string
  name: string
  /** owner/name. */
  full_name: string
  /** The forge's host, then owner/name. */
  label: string
  web_url: string
  /** The token's last four characters, such as "…a1b2". */
  token_hint: string
  interval_seconds: number
  default_branch: string
  status: GiteaRepoStatus
  last_poll_at: string | null
  last_success_at: string | null
  last_error: string
  last_warning: string
  last_duration_ms: number | null
  next_poll_at: string | null
  failures: number
  /** The crons of its scheduled workflows, each a job. */
  jobs: number
  created_at: string
  team_id: number
}

export interface GiteaRepoInput {
  base_url?: string
  flavour?: GiteaFlavour
  owner?: string
  name?: string
  token?: string
  interval_seconds?: number
  team_id?: number
}

export interface GiteaTestResult {
  ok: boolean
  error?: string
  repo: GiteaRepo
}

/** Where a Gitea or Forgejo job comes from (job detail). */
export interface GiteaJobInfo {
  repo_id: number
  repo: string
  repo_url: string
  flavour: GiteaFlavour
  /** The workflow file in the repository. */
  path: string
  file_url: string
  /** The workflow's name. */
  workflow: string
}

/** Bounds of the poll interval, in seconds. */
export const GITEA_INTERVAL = { min: 120, max: 3600, default: 300 }
export const GITEA_TOKEN = /^[A-Za-z0-9_.-]{20,255}$/
const SEGMENT = /^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$/

/** Checks a forge's address as the server does: https, no user, query, fragment or /api; null when invalid. */
export function parseBaseURL(text: string): string | null {
  const value = text.trim().replace(/\/+$/, '')
  let url: URL
  try {
    url = new URL(value)
  } catch {
    return null
  }
  if (url.protocol !== 'https:' || !url.hostname || url.username || url.password || url.search || url.hash || value.includes('?') || value.includes('#')) return null
  const path = url.pathname.replace(/\/+$/, '')
  if (/(^|\/)api(\/|$)/.test(path) || path.includes('..') || value.length > 200) return null
  return `https://${url.host.toLowerCase()}${path}`
}

/** Checks an owner or a repository's name (letters, digits, - _ and ., not starting with a dot). */
export function validSegment(text: string): boolean {
  return SEGMENT.test(text) && !text.includes('..')
}

/**
 * Reads a repository as owner/name, or as its address on the forge at base
 * (https://codeberg.org/acme/backups, …/backups.git, …/actions): the owner
 * and name, and the forge's address when an address of another forge was
 * given. null when it is neither.
 */
export function parseRepo(text: string, base: string): { owner: string; name: string; base?: string } | null {
  let value = text.trim()
  let found: string | undefined
  if (/^https?:\/\//i.test(value)) {
    const prefix = base && value.toLowerCase().startsWith(`${base.toLowerCase()}/`) ? base : null
    if (prefix) value = value.slice(prefix.length + 1)
    else {
      let url: URL
      try {
        url = new URL(value)
      } catch {
        return null
      }
      if (url.protocol !== 'https:') return null
      found = `https://${url.host.toLowerCase()}`
      value = url.pathname
    }
    // An address may go on past the repository (…/actions, …/src/branch/main).
    value = value.replace(/^\/+/, '').split('/').slice(0, 2).join('/')
  }
  const [owner, rawName, ...rest] = value.replace(/^\/+|\/+$/g, '').split('/')
  const name = (rawName ?? '').replace(/\.git$/, '')
  if (rest.length || !owner || !validSegment(owner) || !validSegment(name) || /\.git$/i.test(name)) return null
  return found && found !== base ? { owner, name, base: found } : { owner, name }
}

export const giteaApi = {
  list: () => request<{ items: GiteaRepo[]; total: number }>('GET', '/api/gitea/repos'),
  get: (id: number) => request<GiteaRepo>('GET', `/api/gitea/repos/${id}`),
  create: (body: GiteaRepoInput) => request<GiteaRepo>('POST', '/api/gitea/repos', body),
  update: (id: number, body: GiteaRepoInput) => request<GiteaRepo>('PATCH', `/api/gitea/repos/${id}`, body),
  /** Deletes it, or answers the approval request its team requires. */
  remove: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/gitea/repos/${id}`),
  test: (id: number) => request<GiteaTestResult>('POST', `/api/gitea/repos/${id}/test`),
}

export const giteaKeys = {
  all: ['gitea-repos'] as const,
}

/** The server answers 409 to every Gitea route without CRONCROW_SECRET_KEY. */
export const isGiteaOff = (error: unknown) => error instanceof ApiError && error.status === 409

export const useGiteaRepos = () => useQuery({ queryKey: giteaKeys.all, queryFn: giteaApi.list, refetchInterval: 30_000 })

/** The forge's name, as shown in sentences ("Open the run on Forgejo"). */
export const forgeName = (flavour: GiteaFlavour | undefined) => (flavour === 'forgejo' ? 'Forgejo' : 'Gitea')
