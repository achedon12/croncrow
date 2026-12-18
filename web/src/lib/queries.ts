import { keepPreviousData, useQueries, useQuery } from '@tanstack/react-query'
import { api } from './api'
import { HOUR } from './activity'
import { JOBS_PER_PAGE } from './filters'
import type { Job, JobFilters, Run } from './types'

export const RUNS_PER_PAGE = 12
/** Runs shown as ticks on a job row. */
export const STRIP_RUNS = 20
/** Runs plotted on a job's page. */
export const CHART_RUNS = 40
export const ALERTS_PER_PAGE = 25

export const keys = {
  setup: ['setup'] as const,
  authMethods: ['auth-methods'] as const,
  session: ['session'] as const,
  health: ['health'] as const,
  overview: ['overview'] as const,
  hosts: ['hosts'] as const,
  host: (id: number) => ['hosts', id] as const,
  jobs: (filters: JobFilters) => ['jobs', 'list', filters] as const,
  job: (id: number) => ['jobs', id] as const,
  jobRuns: (id: number, page: number) => ['jobs', id, 'runs', page] as const,
  recentRuns: (id: number, count: number) => ['jobs', id, 'recent', count] as const,
  dayRuns: (id: number) => ['jobs', id, 'day'] as const,
  allJobs: ['jobs', 'all'] as const,
  run: (id: number) => ['runs', id] as const,
  alerts: (page: number) => ['alerts', page] as const,
  channels: ['channels'] as const,
  tokens: ['enrollment-tokens'] as const,
  settings: ['settings'] as const,
  checks: ['jobs', 'checks'] as const,
  silences: ['silences'] as const,
  calendar: (hours: number, tag = '') => ['calendar', hours, tag] as const,
  tags: ['tags'] as const,
  apiTokens: ['api-tokens'] as const,
  stats: ['stats'] as const,
  users: ['users'] as const,
  scheduleWarnings: (schedule: string, timezone: string) => ['schedule-warnings', schedule, timezone] as const,
  pushKey: ['push', 'key'] as const,
  pushDevices: ['push', 'devices'] as const,
  allPushDevices: ['push', 'all-devices'] as const,
}

const LIVE = 30_000

/** The overview, of the whole fleet or of what carries `tag`. */
export const useOverview = (enabled = true, tag?: string) =>
  useQuery({
    queryKey: tag ? [...keys.overview, tag] : keys.overview,
    queryFn: () => api.overview(tag),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
    enabled,
  })
export const useHosts = (enabled = true) => useQuery({ queryKey: keys.hosts, queryFn: api.hosts, refetchInterval: LIVE, enabled })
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
export const useChecks = () => useQuery({ queryKey: keys.checks, queryFn: api.checks, refetchInterval: LIVE })
export const useSilences = (enabled = true) => useQuery({ queryKey: keys.silences, queryFn: api.silences, refetchInterval: 60_000, enabled })
export const useCalendar = (hours: 24 | 168, tag?: string) =>
  useQuery({
    queryKey: keys.calendar(hours, tag),
    queryFn: () => api.calendar(hours, tag),
    placeholderData: keepPreviousData,
    refetchInterval: 5 * 60_000,
  })
/** The tags in use, with their counts. */
export const useTags = (enabled = true) => useQuery({ queryKey: keys.tags, queryFn: api.tags, staleTime: 30_000, enabled })
export const useApiTokens = () => useQuery({ queryKey: keys.apiTokens, queryFn: api.apiTokens })
export const useStats = (enabled = true) => useQuery({ queryKey: keys.stats, queryFn: api.stats, enabled })
export const useUsers = (enabled = true) => useQuery({ queryKey: keys.users, queryFn: api.users, enabled })
/** The hints about a cron schedule being typed (`schedule` empty: none). */
export const useScheduleWarnings = (schedule: string, timezone: string) =>
  useQuery({
    queryKey: keys.scheduleWarnings(schedule, timezone),
    queryFn: async () => (await api.scheduleWarnings(schedule, timezone)).schedule_warnings,
    enabled: schedule !== '',
    retry: false,
    staleTime: Infinity,
  })
export const usePushKey = (enabled = true) => useQuery({ queryKey: keys.pushKey, queryFn: api.pushKey, staleTime: Infinity, enabled })
export const usePushDevices = () => useQuery({ queryKey: keys.pushDevices, queryFn: api.pushDevices })
export const useAllPushDevices = (enabled = true) => useQuery({ queryKey: keys.allPushDevices, queryFn: api.allPushDevices, enabled })
export const useHealth = () => useQuery({ queryKey: keys.health, queryFn: api.health, staleTime: Infinity })

/** The latest runs of a job, newest first, for run strips and charts. */
export const useRecentRuns = (id: number, count: number = STRIP_RUNS, enabled = true) =>
  useQuery({
    queryKey: keys.recentRuns(id, count),
    queryFn: async () => (await api.jobRuns(id, 1, count)).items,
    enabled,
    staleTime: 30_000,
    refetchInterval: 60_000,
  })

const MAX_JOB_PAGES = 5

/** Every job (up to 1,000), for the overview. */
export const useAllJobs = () =>
  useQuery({
    queryKey: keys.allJobs,
    queryFn: async () => {
      const first = await api.jobs({ page: 1 }, 200)
      const items = [...first.items]
      for (let page = 2; items.length < first.total && page <= MAX_JOB_PAGES; page++) {
        items.push(...(await api.jobs({ page }, 200)).items)
      }
      return items
    },
    refetchInterval: LIVE,
  })

const DAY_PAGES = 3

/** The runs of the last 24 hours of a job (at most 600). */
async function lastDayRuns(id: number): Promise<Run[]> {
  const since = Date.now() - 24 * HOUR
  const runs: Run[] = []
  for (let page = 1; page <= DAY_PAGES; page++) {
    const { items, total } = await api.jobRuns(id, page, 200)
    runs.push(...items)
    const oldest = items.at(-1)
    if (!oldest || runs.length >= total || new Date(oldest.started_at).getTime() < since) break
  }
  return runs
}

/** The last day of runs of each job, keyed by job id; `pending` until the first answers arrive. */
export function useFleetRuns(jobs: Job[] | undefined) {
  return useQueries({
    queries: (jobs ?? []).map((job) => ({
      queryKey: keys.dayRuns(job.id),
      queryFn: () => lastDayRuns(job.id),
      staleTime: 60_000,
      refetchInterval: 120_000,
    })),
    combine: (results) => {
      const byJob = new Map<number, Run[]>()
      results.forEach((result, index) => {
        const job = jobs?.[index]
        if (job && result.data) byJob.set(job.id, result.data)
      })
      return { byJob, pending: results.some((r) => r.isPending), loaded: byJob.size }
    },
  })
}
