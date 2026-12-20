// GitHub Actions: repositories whose scheduled workflows are monitored
// (docs/api.md#github-repositories, docs/github-actions.md).
import { useQuery } from '@tanstack/react-query'
import { ApiError, request } from './api'
import type { ApprovalHeld } from './types'

export type GitHubRepoStatus = 'new' | 'ok' | 'error'

/** A repository. Its token never leaves the server: only a hint of it is here. */
export interface GitHubRepo {
  id: number
  owner: string
  name: string
  full_name: string
  html_url: string
  /** The token's kind and last four characters, such as "github_pat_…a1b2". */
  token_hint: string
  interval_seconds: number
  default_branch: string
  status: GitHubRepoStatus
  last_poll_at: string | null
  last_success_at: string | null
  last_error: string
  last_warning: string
  last_duration_ms: number | null
  next_poll_at: string | null
  failures: number
  rate_limit_remaining: number | null
  rate_limit_reset_at: string | null
  /** The crons of its scheduled workflows, each a job. */
  jobs: number
  created_at: string
  team_id: number
}

export interface GitHubRepoInput {
  owner?: string
  name?: string
  token?: string
  interval_seconds?: number
  team_id?: number
}

export interface GitHubTestResult {
  ok: boolean
  error?: string
  repo: GitHubRepo
}

/** Where a GitHub job comes from (job detail). */
export interface GitHubJobInfo {
  repo_id: number
  repository: string
  workflow_id: number
  path: string
  workflow_url: string
}

/** Bounds of the poll interval, in seconds. */
export const GITHUB_INTERVAL = { min: 120, max: 3600, default: 300 }
export const GITHUB_OWNER = /^[A-Za-z0-9][A-Za-z0-9_-]{0,38}$/
export const GITHUB_NAME = /^[A-Za-z0-9._-]{1,100}$/
export const GITHUB_TOKEN = /^[A-Za-z0-9_]{20,255}$/

/**
 * Reads "owner/name", or a repository's URL (https://github.com/owner/name,
 * …/name.git), into its owner and name; null when it is neither.
 */
export function parseRepository(text: string): { owner: string; name: string } | null {
  let value = text.trim()
  const url = /^(?:https?:\/\/[^/]+\/|git@[^:]+:)(.+)$/.exec(value)
  if (url) value = url[1]!
  value = value.replace(/\/+$/, '').replace(/\.git$/, '')
  const parts = value.split('/')
  if (parts.length !== 2) return null
  const [owner, name] = parts as [string, string]
  if (!GITHUB_OWNER.test(owner) || !GITHUB_NAME.test(name) || name === '.' || name === '..') return null
  return { owner, name }
}

export const githubApi = {
  list: () => request<{ items: GitHubRepo[]; total: number }>('GET', '/api/github/repos'),
  get: (id: number) => request<GitHubRepo>('GET', `/api/github/repos/${id}`),
  create: (body: GitHubRepoInput) => request<GitHubRepo>('POST', '/api/github/repos', body),
  update: (id: number, body: GitHubRepoInput) => request<GitHubRepo>('PATCH', `/api/github/repos/${id}`, body),
  /** Deletes it, or answers the approval request its team requires. */
  remove: (id: number) => request<ApprovalHeld | undefined>('DELETE', `/api/github/repos/${id}`),
  test: (id: number) => request<GitHubTestResult>('POST', `/api/github/repos/${id}/test`),
}

export const githubKeys = {
  all: ['github-repos'] as const,
}

/** The server answers 409 to every GitHub route without CRONCROW_SECRET_KEY. */
export const isGitHubOff = (error: unknown) => error instanceof ApiError && error.status === 409

export const useGitHubRepos = () => useQuery({ queryKey: githubKeys.all, queryFn: githubApi.list, refetchInterval: 30_000 })
