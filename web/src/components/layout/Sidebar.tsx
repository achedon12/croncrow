import { NavLink, Link } from 'react-router'
import { PanelLeftClose, PanelLeftOpen } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useFormat } from '../../lib/useFormat'
import { useHealth } from '../../lib/queries'
import { CrowMark, Wordmark } from '../Logo'
import { NAV_GROUPS, visibleItems, type NavItem } from './nav'
import { useCanAny, useIsAdmin } from '../../lib/session'
import { useAttention } from './useAttention'

function Count({ value, collapsed }: { value: number; collapsed: boolean }) {
  const f = useFormat()
  if (!value) return null
  return collapsed ? (
    <span aria-hidden="true" className="absolute right-2 top-1.5 size-2 rounded-full bg-danger ring-2 ring-nav" />
  ) : (
    <span className="tabular ml-auto rounded-full bg-danger-soft px-1.5 py-px text-[0.6875rem] font-semibold text-danger">{f.number(value)}</span>
  )
}

function Item({ item, collapsed, count }: { item: NavItem; collapsed: boolean; count: number }) {
  const { t, tn } = useI18n()
  const Icon = item.icon
  const label = t(item.label)
  const attention = count ? tn(item.badge === 'hosts' ? 'nav.hostsAttention' : item.badge === 'approvals' ? 'nav.approvalsAttention' : 'nav.jobsAttention', count) : null
  return (
    <li>
      <NavLink
        to={item.to}
        end={item.end}
        title={collapsed ? label : undefined}
        aria-label={collapsed ? (attention ? `${label}, ${attention}` : label) : undefined}
        className={({ isActive }) =>
          cn(
            'group relative flex h-8 items-center gap-2.5 rounded-lg text-13 font-medium transition-colors duration-150',
            collapsed ? 'justify-center px-0' : 'px-2.5',
            isActive ? 'bg-surface text-fg shadow-xs ring-1 ring-border' : 'text-fg-2 hover:bg-surface-2 hover:text-fg',
          )
        }
      >
        {({ isActive }) => (
          <>
            <Icon
              className={cn('size-4 shrink-0', isActive ? 'text-accent-text' : 'text-fg-3 group-hover:text-fg-2')}
              aria-hidden="true"
              strokeWidth={isActive ? 2.25 : 2}
            />
            {collapsed ? null : <span className="truncate">{label}</span>}
            {collapsed ? null : attention ? <span className="sr-only">, {attention}</span> : null}
            <Count value={count} collapsed={collapsed} />
          </>
        )}
      </NavLink>
    </li>
  )
}

/** The desktop sidebar: grouped navigation, collapsible to an icon rail. */
export function Sidebar({ collapsed, onToggle }: { collapsed: boolean; onToggle: () => void }) {
  const isAdmin = useIsAdmin()
  const isTeamAdmin = useCanAny('admin')
  const { t } = useI18n()
  const attention = useAttention()
  const health = useHealth()
  const ToggleIcon = collapsed ? PanelLeftOpen : PanelLeftClose
  return (
    <aside
      data-chrome=""
      aria-label={t('nav.sidebar')}
      className={cn(
        'fixed inset-y-0 left-0 z-30 hidden flex-col border-r border-border bg-nav transition-[width] duration-200 ease-out lg:flex',
        collapsed ? 'w-16' : 'w-60',
      )}
    >
      <div className={cn('flex h-14 shrink-0 items-center', collapsed ? 'justify-center' : 'px-4')}>
        <Link to="/" className="rounded-md" aria-label={t('nav.home')}>
          {collapsed ? <CrowMark className="size-7 text-fg" /> : <Wordmark />}
        </Link>
      </div>
      <nav aria-label={t('nav.main')} className="scroll-thin flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-3 pt-2 pb-4">
        {NAV_GROUPS.map((group) => (
          <div key={group.label}>
            {collapsed ? (
              <div className="mx-2 mb-2 h-px bg-border" aria-hidden="true" />
            ) : (
              <p className="px-2.5 pb-1.5 text-xs font-medium text-fg-3">{t(group.label)}</p>
            )}
            <ul className="space-y-0.5">
              {visibleItems(group.items, isAdmin, isTeamAdmin).map((item) => (
                <Item key={item.to} item={item} collapsed={collapsed} count={item.badge ? attention[item.badge] : 0} />
              ))}
            </ul>
          </div>
        ))}
      </nav>
      <div className={cn('flex shrink-0 items-center border-t border-border p-3', collapsed ? 'justify-center' : 'justify-between')}>
        {collapsed ? null : (
          <span className="tabular truncate pl-1 text-xs text-fg-3" translate="no">
            {health.data ? `v${health.data.version}` : ''}
          </span>
        )}
        <button
          type="button"
          onClick={onToggle}
          aria-label={collapsed ? t('nav.expand') : t('nav.collapse')}
          title={collapsed ? t('nav.expand') : t('nav.collapse')}
          aria-expanded={!collapsed}
          className="grid size-8 place-items-center rounded-lg text-fg-3 transition-colors hover:bg-surface-2 hover:text-fg"
        >
          <ToggleIcon className="size-4" aria-hidden="true" />
        </button>
      </div>
    </aside>
  )
}
