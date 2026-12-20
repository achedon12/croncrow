// GitLab CI: projects whose pipeline schedules are monitored
// (docs/api.md#gitlab-projects, docs/gitlab-ci.md).
import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from './api'
import type { ApprovalHeld } from './types'

export type GitLabProjectStatus = 'new' | 'ok' | 'error'

/** A project. Its token never leaves the server: only a hint of it is here. */
export interface GitLabProject {
  id: number
  /** The GitLab it lives on, such as https://gitlab.com. */
  base_url: string
  /** Its full path, such as group/subgroup/project. */
  path: string
  /** The path, preceded by the GitLab's host when it is not gitlab.com. */
  name: string
  web_url: string
  /** The token's kind and last four characters, such as "glpat-…a1b2". */
  token_hint: string
  interval_seconds: number
  status: GitLabProjectStatus
  last_poll_at: string | null
  last_success_at: string | null
  last_error: string
  last_warning: string
  last_duration_ms: number | null
  next_poll_at: string | null
  failures: number
  rate_limit_remaining: number | null
  rate_limit_reset_at: string | null
  /** Its pipeline schedules, each a job. */
  jobs: number
  created_at: string
  team_id: number
}

export interface GitLabProjectInput {
  base_url?: string
  path?: string
  token?: string
  interval_seconds?: number
  team_id?: number
}

export interface GitLabTestResult {
  ok: boolean
  error?: string
  project: GitLabProject
}

/** Where a GitLab job comes from (job detail). */
export interface GitLabJobInfo {
  project_id: number
  project: string
  project_url: string
  schedule_id: number
  ref: string
  schedule_url: string
}

export const GITLAB_DEFAULT_URL = 'https://gitlab.com'
/** Bounds of the poll interval, in seconds. */
export const GITLAB_INTERVAL = { min: 120, max: 3600, default: 300 }
export const GITLAB_TOKEN = /^[A-Za-z0-9_.-]{20,255}$/
const SEGMENT = /^[A-Za-z0-9_][A-Za-z0-9_.-]*$/

/** Checks a GitLab's address as the server does: https, no user, query, fragment or /api; null when invalid. */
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

/** Checks a project's full path (group/project, group/subgroup/project). */
export function validPath(path: string): boolean {
  const parts = path.split('/')
  return path.length <= 255 && parts.length >= 2 && parts.length <= 21 && parts.every((part) => SEGMENT.test(part)) && !path.includes('..') && !path.endsWith('.git')
}

/**
 * Reads a project's full path, or its address on the GitLab at base
 * (https://gitlab.example.com/group/project, …/project.git, …/-/pipelines):
 * the path, and the GitLab's address when an address of another GitLab
 * was given. null when it is neither.
 */
export function parseProject(text: string, base: string): { path: string; base?: string } | null {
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
  }
  value = value.split('/-/')[0]!.replace(/^\/+|\/+$/g, '').replace(/\.git$/, '')
  if (!validPath(value)) return null
  return found && found !== base ? { path: value, base: found } : { path: value }
}

export const gitlabApi = {
  list: () => request<{ items: GitLabProject[]; total: number }>('GET', '/api/gitlab/projects'),
  get: (id: number) => request<GitLabProject>('GET', `/api/gitlab/projects/${id}`),
  create: (body: GitLabProjectInput) => request<GitLabProject>('POST', '/api/gitlab/projects', body),
  update: (id: number, body: GitLabProjectInput) => request<GitLabProject>('PATCH', `/api/gitlab/projects/${id}`, body),
  /** Deletes it, or answers the approval request its team requires. */
  remove: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/gitlab/projects/${id}`),
  test: (id: number) => request<GitLabTestResult>('POST', `/api/gitlab/projects/${id}/test`),
}

export const gitlabKeys = {
  all: ['gitlab-projects'] as const,
}

/** The server answers 409 to every GitLab route without CRONCROW_SECRET_KEY. */
export const isGitLabOff = (error: unknown) => error instanceof ApiError && error.status === 409

export const useGitLabProjects = () => useQuery({ queryKey: gitlabKeys.all, queryFn: gitlabApi.list, refetchInterval: 30_000 })
