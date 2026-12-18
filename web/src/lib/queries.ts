import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { api } from './api'
import { JOBS_PER_PAGE } from './filters'
import type { JobFilters } from './types'

export const RUNS_PER_PAGE = 10
export const ALERTS_PER_PAGE = 25

export const keys = {
  setup: ['setup'] as const,
  session: ['session'] as const,
  health: ['health'] as const,
  overview: ['overview'] as const,
  hosts: ['hosts'] as const,
  host: (id: number) => ['hosts', id] as const,
  jobs: (filters: JobFilters) => ['jobs', 'list', filters] as const,
  job: (id: number) => ['jobs', id] as const,
  jobRuns: (id: number, page: number) => ['jobs', id, 'runs', page] as const,
  run: (id: number) => ['runs', id] as const,
  alerts: (page: number) => ['alerts', page] as const,
  channels: ['channels'] as const,
  tokens: ['enrollment-tokens'] as const,
  settings: ['settings'] as const,
}

const LIVE = 30_000

export const useOverview = () => useQuery({ queryKey: keys.overview, queryFn: api.overview, refetchInterval: LIVE })
export const useHosts = () => useQuery({ queryKey: keys.hosts, queryFn: api.hosts, refetchInterval: LIVE })
export const useHost = (id: number) =>
  useQuery({ queryKey: keys.host(id), queryFn: () => api.host(id), refetchInterval: LIVE })
export const useJobs = (filters: JobFilters) =>
  useQuery({
    queryKey: keys.jobs(filters),
    queryFn: () => api.jobs(filters, JOBS_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
export const useJob = (id: number) =>
  useQuery({
    queryKey: keys.job(id),
    queryFn: () => api.job(id),
    // While the agent applies a full-tracking change, check more often.
    refetchInterval: (query) => (query.state.data?.full_tracking_pending ? 5_000 : LIVE),
  })
export const useJobRuns = (id: number, page: number) =>
  useQuery({
    queryKey: keys.jobRuns(id, page),
    queryFn: () => api.jobRuns(id, page, RUNS_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
export const useRun = (id: number | null) =>
  useQuery({
    queryKey: keys.run(id ?? 0),
    queryFn: () => api.run(id!),
    enabled: id !== null,
    refetchInterval: (query) => (query.state.data?.status === 'running' ? 5_000 : false),
  })
export const useAlerts = (page: number) =>
  useQuery({
    queryKey: keys.alerts(page),
    queryFn: () => api.alerts(page, ALERTS_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
export const useChannels = () => useQuery({ queryKey: keys.channels, queryFn: api.channels })
export const useTokens = () => useQuery({ queryKey: keys.tokens, queryFn: api.enrollmentTokens })
export const useSettings = () => useQuery({ queryKey: keys.settings, queryFn: api.settings })
export const useHealth = () => useQuery({ queryKey: keys.health, queryFn: api.health, staleTime: Infinity })
