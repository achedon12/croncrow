import { Bell, BellOff, CalendarRange, KeyRound, LayoutDashboard, ListChecks, RadioTower, Send, Server, Settings, type LucideIcon } from 'lucide-react'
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
      { to: '/checks', label: 'nav.checks', icon: RadioTower },
      { to: '/calendar', label: 'nav.calendar', icon: CalendarRange },
    ],
  },
  {
    label: 'nav.configuration',
    items: [
      { to: '/silences', label: 'nav.silences', icon: BellOff },
      { to: '/notifications', label: 'nav.notifications', icon: Send },
      { to: '/agents', label: 'nav.agents', icon: KeyRound },
      { to: '/settings', label: 'nav.settings', icon: Settings },
    ],
  },
]

export const ALL_NAV_ITEMS = NAV_GROUPS.flatMap((group) => group.items)

/** The first four destinations sit in the phone's bottom bar; the rest under "More". */
export const BOTTOM_ITEMS = ALL_NAV_ITEMS.slice(0, 4)
export const MORE_ITEMS = ALL_NAV_ITEMS.slice(4)
