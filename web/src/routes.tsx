import type { RouteObject } from 'react-router'
import { AppShell } from './components/layout/AppShell'
import { SetupPage } from './pages/SetupPage'
import { LoginPage } from './pages/LoginPage'
import { OverviewPage } from './pages/OverviewPage'
import { NotFoundPage } from './pages/NotFoundPage'
import { RouteError } from './RouteError'

// Pages past the overview load on demand, so the first screen arrives quickly.
export const routes: RouteObject[] = [
  { path: '/setup', element: <SetupPage />, errorElement: <RouteError /> },
  { path: '/login', element: <LoginPage />, errorElement: <RouteError /> },
  {
    element: <AppShell />,
    errorElement: <RouteError />,
    children: [
      { index: true, element: <OverviewPage /> },
      { path: 'hosts', lazy: async () => ({ Component: (await import('./pages/HostsPage')).HostsPage }) },
      { path: 'hosts/:id', lazy: async () => ({ Component: (await import('./pages/HostDetailPage')).HostDetailPage }) },
      { path: 'jobs', lazy: async () => ({ Component: (await import('./pages/JobsPage')).JobsPage }) },
      { path: 'jobs/hygiene', lazy: async () => ({ Component: (await import('./pages/hygiene/HygienePage')).HygienePage }) },
      { path: 'jobs/duplicates', lazy: async () => ({ Component: (await import('./pages/duplicates/DuplicatesPage')).DuplicatesPage }) },
      { path: 'jobs/:id', lazy: async () => ({ Component: (await import('./pages/job/JobDetailPage')).JobDetailPage }) },
      { path: 'runs', lazy: async () => ({ Component: (await import('./pages/runs/RunsPage')).RunsPage }) },
      { path: 'checks', lazy: async () => ({ Component: (await import('./pages/checks/ChecksPage')).ChecksPage }) },
      { path: 'calendar', lazy: async () => ({ Component: (await import('./pages/CalendarPage')).CalendarPage }) },
      { path: 'silences', lazy: async () => ({ Component: (await import('./pages/silences/SilencesPage')).SilencesPage }) },
      { path: 'slos', lazy: async () => ({ Component: (await import('./pages/slo/SLOsPage')).SLOsPage }) },
      { path: 'holidays', lazy: async () => ({ Component: (await import('./pages/holidays/HolidayCalendarsPage')).HolidayCalendarsPage }) },
      { path: 'holidays/:id', lazy: async () => ({ Component: (await import('./pages/holidays/HolidayCalendarPage')).HolidayCalendarPage }) },
      { path: 'slos/:id', lazy: async () => ({ Component: (await import('./pages/slo/SLODetailPage')).SLODetailPage }) },
      { path: 'chains', lazy: async () => ({ Component: (await import('./pages/chains/ChainsPage')).ChainsPage }) },
      { path: 'teams', lazy: async () => ({ Component: (await import('./pages/teams/TeamsPage')).TeamsPage }) },
      { path: 'alerts', lazy: async () => ({ Component: (await import('./pages/AlertsPage')).AlertsPage }) },
      { path: 'notifications', lazy: async () => ({ Component: (await import('./pages/channels/ChannelsPage')).ChannelsPage }) },
      { path: 'agents', lazy: async () => ({ Component: (await import('./pages/agents/AgentsPage')).AgentsPage }) },
      { path: 'incidents', lazy: async () => ({ Component: (await import('./pages/incidents/IncidentsPage')).IncidentsPage }) },
      { path: 'incidents/:id', lazy: async () => ({ Component: (await import('./pages/incidents/IncidentDetailPage')).IncidentDetailPage }) },
      { path: 'approvals', lazy: async () => ({ Component: (await import('./pages/approvals/ApprovalsPage')).ApprovalsPage }) },
      { path: 'postmortems', lazy: async () => ({ Component: (await import('./pages/postmortems/PostmortemsPage')).PostmortemsPage }) },
      { path: 'postmortems/:id', lazy: async () => ({ Component: (await import('./pages/postmortems/PostmortemPage')).PostmortemPage }) },
      { path: 'reports', lazy: async () => ({ Component: (await import('./pages/reports/ReportsPage')).ReportsPage }) },
      { path: 'search', lazy: async () => ({ Component: (await import('./pages/search/SearchPage')).SearchPage }) },
      { path: 'search/output', lazy: async () => ({ Component: (await import('./pages/search/OutputSearchPage')).OutputSearchPage }) },
      { path: 'github', lazy: async () => ({ Component: (await import('./pages/github/GitHubPage')).GitHubPage }) },
      { path: 'gitlab', lazy: async () => ({ Component: (await import('./pages/gitlab/GitLabPage')).GitLabPage }) },
      { path: 'gitea', lazy: async () => ({ Component: (await import('./pages/gitea/GiteaPage')).GiteaPage }) },
      { path: 'status-pages', lazy: async () => ({ Component: (await import('./pages/status-pages/StatusPagesPage')).StatusPagesPage }) },
      {
        path: 'status-pages/:id/announcements',
        lazy: async () => ({ Component: (await import('./pages/status-pages/AnnouncementsPage')).AnnouncementsPage }),
      },
      { path: 'storage', lazy: async () => ({ Component: (await import('./pages/storage/StoragePage')).StoragePage }) },
      { path: 'audit', lazy: async () => ({ Component: (await import('./pages/audit/AuditPage')).AuditPage }) },
      { path: 'tools/cron', lazy: async () => ({ Component: (await import('./pages/tools/CronToolPage')).CronToolPage }) },
      { path: 'settings', lazy: async () => ({ Component: (await import('./pages/settings/SettingsPage')).SettingsPage }) },
      { path: '*', element: <NotFoundPage /> },
    ],
  },
]
