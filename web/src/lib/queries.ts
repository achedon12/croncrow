import { keepPreviousData, useInfiniteQuery, useQueries, useQuery } from '@tanstack/react-query'
import { api } from './api'
import { HOUR } from './activity'
import { JOBS_PER_PAGE } from './filters'
import type { ApprovalFilters, AuditFilters, DeployFilters, IncidentFilters, PostmortemFilters, Job, JobFilters, NoteTarget, OutputSearchFilters, ReportFilters, Run, RunFilters, SavedViewKind, SearchScope } from './types'

export const RUNS_PER_PAGE = 12
/** Rows of the runs list. */
export const RUN_LIST_PER_PAGE = 50
/** Runs shown as ticks on a job row. */
export const STRIP_RUNS = 20
/** Runs plotted on a job's page. */
export const CHART_RUNS = 40
export const ALERTS_PER_PAGE = 25
export const INCIDENTS_PER_PAGE = 20
export const POSTMORTEMS_PER_PAGE = 20
export const AUDIT_PER_PAGE = 50

export const keys = {
  setup: ['setup'] as const,
  authMethods: ['auth-methods'] as const,
  session: ['session'] as const,
  twoFactor: ['two-factor'] as const,
  notifyPrefs: ['account', 'notifications'] as const,
  health: ['health'] as const,
  overview: ['overview'] as const,
  hosts: ['hosts'] as const,
  host: (id: number) => ['hosts', id] as const,
  jobs: (filters: JobFilters) => ['jobs', 'list', filters] as const,
  job: (id: number) => ['jobs', id] as const,
  jobRuns: (id: number, page: number) => ['jobs', id, 'runs', page] as const,
  jobChanges: (id: number, page: number) => ['jobs', id, 'changes', page] as const,
  recentRuns: (id: number, count: number) => ['jobs', id, 'recent', count] as const,
  dayRuns: (id: number) => ['jobs', id, 'day'] as const,
  allJobs: ['jobs', 'all'] as const,
  run: (id: number) => ['runs', id] as const,
  notes: (target: NoteTarget, id: number) => ['notes', target, id] as const,
  runList: (filters: RunFilters) => ['runs', 'list', filters] as const,
  views: ['views'] as const,
  alerts: (page: number) => ['alerts', page] as const,
  channels: ['channels'] as const,
  tokens: ['enrollment-tokens'] as const,
  settings: ['settings'] as const,
  checks: ['jobs', 'checks'] as const,
  silences: ['silences'] as const,
  calendar: (hours: number, tag = '') => ['calendar', hours, tag] as const,
  tags: ['tags'] as const,
  apiTokens: ['api-tokens'] as const,
  scim: ['scim'] as const,
  scimTokens: ['scim', 'tokens'] as const,
  scimUsers: ['scim', 'users'] as const,
  scimGroups: ['scim', 'groups'] as const,
  icalFeeds: ['ical-feeds'] as const,
  exportDestinations: ['export-destinations'] as const,
  auditWebhook: ['audit-webhook'] as const,
  stats: ['stats'] as const,
  users: ['users'] as const,
  teams: ['teams'] as const,
  teamMembers: (id: number) => ['teams', id, 'members'] as const,
  teamRetention: (id: number) => ['teams', id, 'retention'] as const,
  tagOwners: ['tag-owners'] as const,
  chains: ['chains'] as const,
  duplicates: (intended: boolean, job = 0) => ['duplicates', intended, job] as const,
  hygiene: (filters: object) => ['hygiene', filters] as const,
  jobHygiene: (id: number) => ['hygiene', 'job', id] as const,
  jobChains: (id: number) => ['chains', id] as const,
  slos: ['slos'] as const,
  jobSLOs: (id: number) => ['slos', 'job', id] as const,
  slo: (id: number) => ['slos', id] as const,
  sloHistory: (id: number) => ['slos', id, 'history'] as const,
  holidayCalendars: ['holiday-calendars'] as const,
  jobHolidayCalendars: (id: number) => ['holiday-calendars', 'job', id] as const,
  holidayCalendar: (id: number) => ['holiday-calendars', id] as const,
  jobRunbooks: (id: number) => ['runbooks', 'job', id] as const,
  tagRunbooks: ['runbooks', 'tags'] as const,
  runbookVersions: (of: { job?: number; tag?: string }) => ['runbooks', 'versions', of.job ?? 0, of.tag ?? ''] as const,
  scheduleWarnings: (schedule: string, timezone: string) => ['schedule-warnings', schedule, timezone] as const,
  pushKey: ['push', 'key'] as const,
  pushDevices: ['push', 'devices'] as const,
  allPushDevices: ['push', 'all-devices'] as const,
  incidents: ['incidents'] as const,
  incidentList: (filters: IncidentFilters) => ['incidents', 'list', filters] as const,
  incident: (id: number) => ['incidents', id] as const,
  postmortems: ['postmortems'] as const,
  postmortemList: (filters: PostmortemFilters) => ['postmortems', 'list', filters] as const,
  postmortem: (id: number) => ['postmortems', id] as const,
  deploys: ['deploys'] as const,
  approvals: ['approvals'] as const,
  escalations: ['escalations'] as const,
  report: (filters: ReportFilters) => ['reports', filters] as const,
  audit: (filters: AuditFilters) => ['audit', filters] as const,
  search: (q: string, scope: SearchScope) => ['search', scope, q] as const,
  storage: ['storage'] as const,
  backups: ['backups'] as const,
  statusPages: ['status-pages'] as const,
  announcements: (page: number) => ['status-pages', page, 'announcements'] as const,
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
    // While the agent applies a full-tracking change or picks up a run-now request, check more often.
    refetchInterval: (query) => {
      const runNow = query.state.data?.run_now
      if (runNow && (runNow.state === 'pending' || (runNow.state === 'started' && !runNow.done_at))) return 3_000
      return query.state.data?.full_tracking_pending ? 5_000 : LIVE
    },
  })
export const useJobRuns = (id: number, page: number) =>
  useQuery({
    queryKey: keys.jobRuns(id, page),
    queryFn: () => api.jobRuns(id, page, RUNS_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
export const CHANGES_PER_PAGE = 20
export const useJobChanges = (id: number, page: number, enabled = true) =>
  useQuery({
    queryKey: keys.jobChanges(id, page),
    queryFn: () => api.jobChanges(id, page, CHANGES_PER_PAGE),
    placeholderData: keepPreviousData,
    enabled,
  })
export const useRun = (id: number | null) =>
  useQuery({
    queryKey: keys.run(id ?? 0),
    queryFn: () => api.run(id!),
    enabled: id !== null,
    refetchInterval: (query) => (query.state.data?.status === 'running' ? 5_000 : false),
  })
/** The runs list, across the jobs the caller sees. */
export const useRunList = (filters: RunFilters) =>
  useQuery({
    queryKey: keys.runList(filters),
    queryFn: () => api.runs(filters, RUN_LIST_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
/** The caller's saved views and those shared with their teams (all kinds, filtered here). */
export const useSavedViews = (kind?: SavedViewKind, enabled = true) =>
  useQuery({
    queryKey: keys.views,
    queryFn: () => api.views(),
    select: (views) => (kind ? views.filter((view) => view.kind === kind) : views),
    staleTime: 30_000,
    enabled,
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
export const useScim = () => useQuery({ queryKey: keys.scim, queryFn: api.scim })
export const useScimTokens = () => useQuery({ queryKey: keys.scimTokens, queryFn: api.scimTokens })
export const useScimUsers = () => useQuery({ queryKey: keys.scimUsers, queryFn: api.scimUsers })
export const useScimGroups = () => useQuery({ queryKey: keys.scimGroups, queryFn: api.scimGroups })
/** Export destinations (admins), with their delivery status, kept fresh. */
export const useExportDestinations = () =>
  useQuery({ queryKey: keys.exportDestinations, queryFn: api.exportDestinations, select: (page) => page.items, refetchInterval: 15_000 })
/** The audit log stream (admins), with its delivery status, kept fresh. */
export const useAuditWebhook = () => useQuery({ queryKey: keys.auditWebhook, queryFn: api.auditWebhook, refetchInterval: 15_000 })
export const useICalFeeds = () => useQuery({ queryKey: keys.icalFeeds, queryFn: api.icalFeeds })
export const useStats = (enabled = true) => useQuery({ queryKey: keys.stats, queryFn: api.stats, enabled })
export const useUsers = (enabled = true) => useQuery({ queryKey: keys.users, queryFn: api.users, enabled })
export const useTeams = () => useQuery({ queryKey: keys.teams, queryFn: api.teams })
export const useTeamRetention = (id: number) => useQuery({ queryKey: keys.teamRetention(id), queryFn: () => api.teamRetention(id) })
export const useTeamMembers = (id: number, enabled = true) => useQuery({ queryKey: keys.teamMembers(id), queryFn: () => api.teamMembers(id), enabled })
export const useTagOwners = () => useQuery({ queryKey: keys.tagOwners, queryFn: api.tagOwners })
export const useJobRunbooks = (id: number, enabled = true) => useQuery({ queryKey: keys.jobRunbooks(id), queryFn: () => api.jobRunbooks(id), enabled })
export const useTagRunbooks = () => useQuery({ queryKey: keys.tagRunbooks, queryFn: api.tagRunbooks })
/** The duplicate groups the caller sees (with those marked as intended), or the one of a job. */
export const useDuplicates = (intended = false, job = 0, enabled = true) =>
  useQuery({
    queryKey: keys.duplicates(intended, job),
    queryFn: () => api.duplicates({ ...(intended ? { include_intended: 1 as const } : {}), ...(job ? { job } : {}) }),
    refetchInterval: 5 * 60_000,
    enabled,
  })
/** The crontab hygiene findings the caller sees, filtered. */
export const useHygiene = (filters: Parameters<typeof api.hygiene>[0] = {}) =>
  useQuery({ queryKey: keys.hygiene(filters), queryFn: () => api.hygiene(filters), refetchInterval: 5 * 60_000 })
/** The findings of one job (crontab lines and anacron entries). */
export const useJobHygiene = (id: number, enabled = true) =>
  useQuery({ queryKey: keys.jobHygiene(id), queryFn: () => api.jobHygiene(id), enabled })
export const useChainGraph = () => useQuery({ queryKey: ['chains', 'graph'], queryFn: () => api.chainGraph(), refetchInterval: 60_000 })

export const useSLOs = (job?: number) =>
  useQuery({ queryKey: job ? keys.jobSLOs(job) : keys.slos, queryFn: () => api.slos(job), refetchInterval: 60_000 })
export const useSLO = (id: number) => useQuery({ queryKey: keys.slo(id), queryFn: () => api.slo(id), refetchInterval: 60_000 })
export const useHolidayCalendars = (job?: number) =>
  useQuery({ queryKey: job ? keys.jobHolidayCalendars(job) : keys.holidayCalendars, queryFn: () => api.holidayCalendars(job) })
export const useHolidayCalendar = (id: number) => useQuery({ queryKey: keys.holidayCalendar(id), queryFn: () => api.holidayCalendar(id) })
export const useSLOHistory = (id: number) => useQuery({ queryKey: keys.sloHistory(id), queryFn: () => api.sloHistory(id), refetchInterval: 5 * 60_000 })
export const useChains = (job?: number) =>
  useQuery({ queryKey: job ? keys.jobChains(job) : keys.chains, queryFn: () => api.chains(job), refetchInterval: 60_000 })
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
export const useIncidents = (filters: IncidentFilters) =>
  useQuery({
    queryKey: keys.incidentList(filters),
    queryFn: () => api.incidents(filters, INCIDENTS_PER_PAGE),
    placeholderData: keepPreviousData,
    refetchInterval: LIVE,
  })
export const useIncident = (id: number) => useQuery({ queryKey: keys.incident(id), queryFn: () => api.incident(id), refetchInterval: LIVE })
export const usePostmortems = (filters: PostmortemFilters) =>
  useQuery({ queryKey: keys.postmortemList(filters), queryFn: () => api.postmortems(filters, POSTMORTEMS_PER_PAGE), placeholderData: keepPreviousData })
export const usePostmortem = (id: number) => useQuery({ queryKey: keys.postmortem(id), queryFn: () => api.postmortem(id) })
/** The deployment markers of a job (those that apply to it) or of a host (its own and its jobs'), over the last `hours` hours. */
export const useRecentDeploys = (target: { job: number } | { host: number }, hours: number, enabled = true) =>
  useQuery({
    queryKey: [...keys.deploys, 'recent', target, hours],
    queryFn: () => api.deploys({ ...target, from: new Date(Date.now() - hours * HOUR).toISOString() }),
    staleTime: 60_000,
    enabled,
  })
/** Four-eyes approval requests (1.0): pending ones refresh like the rest of the live data. */
export const useApprovals = (filters: ApprovalFilters, enabled = true) =>
  useQuery({ queryKey: [...keys.approvals, filters], queryFn: () => api.approvals(filters), enabled, refetchInterval: LIVE })

/** Deployment markers selected by fixed filters. */
export const useDeploys = (filters: DeployFilters, enabled = true) =>
  useQuery({ queryKey: [...keys.deploys, filters], queryFn: () => api.deploys(filters), enabled })
export const useEscalations = () => useQuery({ queryKey: keys.escalations, queryFn: api.escalations })
export const useReport = (filters: ReportFilters) =>
  useQuery({ queryKey: keys.report(filters), queryFn: () => api.report(filters), placeholderData: keepPreviousData, staleTime: 60_000 })
export const useAudit = (filters: AuditFilters, enabled = true) =>
  useQuery({ queryKey: keys.audit(filters), queryFn: () => api.audit(filters, AUDIT_PER_PAGE), placeholderData: keepPreviousData, enabled })
/** A search; nothing is asked for an empty query. */
export const useSearch = (q: string, scope: SearchScope) =>
  useQuery({
    queryKey: keys.search(q, scope),
    queryFn: () => api.search(q, scope, scope === 'output' || scope === 'all' ? 50 : undefined),
    enabled: q !== '',
    placeholderData: keepPreviousData,
    staleTime: 30_000,
    retry: false,
  })
/** An output search, page after page (next_cursor); nothing is asked while enabled is false. */
export const useOutputSearch = (filters: OutputSearchFilters, enabled: boolean) =>
  useInfiniteQuery({
    queryKey: ['search', 'output', filters],
    queryFn: ({ pageParam }) => api.searchOutput(filters, pageParam),
    initialPageParam: undefined as number | undefined,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    enabled,
    placeholderData: keepPreviousData,
    staleTime: 30_000,
    retry: false,
  })
export const useStorage = () => useQuery({ queryKey: keys.storage, queryFn: api.storage })
export const useBackups = (enabled = true) => useQuery({ queryKey: keys.backups, queryFn: api.backups, enabled })
export const useStatusPages = () => useQuery({ queryKey: keys.statusPages, queryFn: api.statusPages })
export const useAnnouncements = (page: number) => useQuery({ queryKey: keys.announcements(page), queryFn: () => api.announcements(page) })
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

export const useNotifyPrefs = () => useQuery({ queryKey: keys.notifyPrefs, queryFn: api.notifyPrefs })
