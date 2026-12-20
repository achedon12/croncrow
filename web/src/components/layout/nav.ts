import {
  Bell,
  BellOff,
  CalendarCog,
  CalendarOff,
  CalendarRange,
  Copy,
  FileSearch,
  FileText,
  ChartNoAxesColumn,
  Globe,
  HardDrive,
  History,
  KeyRound,
  Link2,
  LayoutDashboard,
  ListChecks,
  Network,
  RadioTower,
  ScrollText,
  Send,
  Server,
  Settings,
  ShieldCheck,
  Siren,
  Stethoscope,
  Target,
  Users,
  type LucideIcon,
} from 'lucide-react'
import type { MessageKey } from '../../i18n/en'
import { GitHubMark } from '../ui/GitHubMark'
import { GitLabMark } from '../ui/GitLabMark'
import { GiteaMark } from '../ui/GiteaMark'

export interface NavItem {
  to: string
  label: MessageKey
  icon: LucideIcon
  end?: boolean
  /** Where the attention count comes from. */
  badge?: 'jobs' | 'hosts' | 'approvals'
  /** Only for server admins (members can't use the page). */
  adminOnly?: boolean
  /** Only for server admins and the admins of a team. */
  teamAdmin?: boolean
}

export const NAV_GROUPS: { label: MessageKey; items: NavItem[] }[] = [
  {
    label: 'nav.monitoring',
    items: [
      { to: '/', label: 'nav.overview', icon: LayoutDashboard, end: true },
      { to: '/jobs', label: 'nav.jobs', icon: ListChecks, badge: 'jobs' },
      { to: '/hosts', label: 'nav.hosts', icon: Server, badge: 'hosts' },
      { to: '/alerts', label: 'nav.alerts', icon: Bell },
      { to: '/runs', label: 'nav.runs', icon: History },
      { to: '/incidents', label: 'nav.incidents', icon: Siren },
      { to: '/approvals', label: 'nav.approvals', icon: ShieldCheck, badge: 'approvals' },
      { to: '/checks', label: 'nav.checks', icon: RadioTower },
      { to: '/chains', label: 'nav.chains', icon: Link2 },
      { to: '/slos', label: 'nav.slos', icon: Target },
      { to: '/calendar', label: 'nav.calendar', icon: CalendarRange },
      { to: '/reports', label: 'nav.reports', icon: ChartNoAxesColumn },
    ],
  },
  {
    label: 'nav.configuration',
    items: [
      { to: '/silences', label: 'nav.silences', icon: BellOff },
      { to: '/holidays', label: 'nav.holidays', icon: CalendarOff },
      { to: '/notifications', label: 'nav.notifications', icon: Send },
      { to: '/status-pages', label: 'nav.statusPages', icon: Globe },
      { to: '/github', label: 'nav.github', icon: GitHubMark },
      { to: '/gitlab', label: 'nav.gitlab', icon: GitLabMark },
      { to: '/gitea', label: 'nav.gitea', icon: GiteaMark },
      { to: '/agents', label: 'nav.agents', icon: KeyRound, teamAdmin: true },
      { to: '/teams', label: 'nav.teams', icon: Users },
      { to: '/storage', label: 'nav.storage', icon: HardDrive, adminOnly: true },
      { to: '/audit', label: 'nav.audit', icon: ScrollText, adminOnly: true },
      { to: '/settings', label: 'nav.settings', icon: Settings },
    ],
  },
  {
    label: 'nav.tools',
    items: [
      { to: '/tools/cron', label: 'nav.cronHelper', icon: CalendarCog },
      { to: '/jobs/hygiene', label: 'nav.hygiene', icon: Stethoscope },
    ],
  },
]

/** The items a user sees: members don't get the admin-only pages, nor the team admin ones unless they administer a team. */
export function visibleItems(items: NavItem[], isAdmin: boolean, isTeamAdmin = false): NavItem[] {
  return isAdmin ? items : items.filter((item) => !item.adminOnly && (!item.teamAdmin || isTeamAdmin))
}

export const ALL_NAV_ITEMS = NAV_GROUPS.flatMap((group) => group.items)

/** Pages reached from another page rather than the sidebar, which the command palette offers too. */
export const PALETTE_PAGES: NavItem[] = [
  { to: '/jobs/duplicates', label: 'duplicates.title', icon: Copy },
  { to: '/chains?view=graph', label: 'chains.graphTitle', icon: Network },
  { to: '/search/output', label: 'osearch.title', icon: FileSearch },
  { to: '/postmortems', label: 'postmortems.title', icon: FileText },
]

/** The first four destinations sit in the phone's bottom bar; the rest under "More". */
export const BOTTOM_ITEMS = ALL_NAV_ITEMS.slice(0, 4)
export const MORE_ITEMS = ALL_NAV_ITEMS.slice(4)
