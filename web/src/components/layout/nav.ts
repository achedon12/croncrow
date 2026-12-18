import { Bell, KeyRound, LayoutDashboard, ListChecks, Send, Server, Settings, type LucideIcon } from 'lucide-react'
import type { MessageKey } from '../../i18n/en'

export interface NavItem {
  to: string
  label: MessageKey
  icon: LucideIcon
  end?: boolean
  /** Where the attention count comes from. */
  badge?: 'jobs' | 'hosts'
}

export const NAV_GROUPS: { label: MessageKey; items: NavItem[] }[] = [
  {
    label: 'nav.monitoring',
    items: [
      { to: '/', label: 'nav.overview', icon: LayoutDashboard, end: true },
      { to: '/jobs', label: 'nav.jobs', icon: ListChecks, badge: 'jobs' },
      { to: '/hosts', label: 'nav.hosts', icon: Server, badge: 'hosts' },
      { to: '/alerts', label: 'nav.alerts', icon: Bell },
    ],
  },
  {
    label: 'nav.configuration',
    items: [
      { to: '/notifications', label: 'nav.notifications', icon: Send },
      { to: '/agents', label: 'nav.agents', icon: KeyRound },
      { to: '/settings', label: 'nav.settings', icon: Settings },
    ],
  },
]

export const ALL_NAV_ITEMS = NAV_GROUPS.flatMap((group) => group.items)

/** The first four destinations sit in the phone's bottom bar; the rest under "More". */
export const BOTTOM_ITEMS = NAV_GROUPS[0]!.items
export const MORE_ITEMS = NAV_GROUPS[1]!.items
