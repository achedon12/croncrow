import { Link } from 'react-router'
import { CircleAlert, CircleCheck, Search } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { useOverview } from '../../lib/queries'
import { Kbd } from '../ui/Badge'
import { Wordmark } from '../Logo'
import { UserMenu } from './UserMenu'
import { isApple } from '../../lib/platform'

/** Fleet health in a few words, always in view. */
function FleetStatus() {
  const { t, tn } = useI18n()
  const overview = useOverview()
  const data = overview.data
  if (!data || data.hosts.total === 0) return null
  const problems = data.jobs.failing + data.jobs.missed + data.hosts.offline
  const ok = problems === 0
  const Icon = ok ? CircleCheck : CircleAlert
  return (
    <Link
      to={ok ? '/' : data.jobs.failing ? '/jobs?status=failing' : data.jobs.missed ? '/jobs?status=missed' : '/hosts'}
      className={cn(
        'hidden h-8 items-center gap-1.5 rounded-full border px-3 text-13 font-medium transition-colors duration-150 md:inline-flex',
        ok ? 'border-border text-fg-2 hover:bg-surface-2' : 'border-danger/30 bg-danger-soft text-danger hover:border-danger/50',
      )}
    >
      <Icon className={cn('size-4', ok ? 'text-success' : 'text-danger')} aria-hidden="true" />
      {ok ? t('topbar.allClear') : tn('topbar.problems', problems)}
    </Link>
  )
}

export function TopBar({ email, onLogout, onSearch }: { email?: string; onLogout: () => void; onSearch: () => void }) {
  const { t } = useI18n()
  const apple = isApple()
  return (
    <header data-chrome="" className="sticky top-0 z-20 border-b border-border bg-canvas/85 pt-[env(safe-area-inset-top)] backdrop-blur-md supports-[backdrop-filter]:bg-canvas/75">
      <div className="mx-auto flex h-14 max-w-[90rem] items-center gap-3 px-4 sm:px-6 lg:px-8">
        <Link to="/" className="rounded-md lg:hidden" aria-label={t('nav.home')}>
          <Wordmark />
        </Link>
        <button
          type="button"
          onClick={onSearch}
          aria-label={t('palette.trigger')}
          aria-keyshortcuts={apple ? 'Meta+K' : 'Control+K'}
          className="group ml-auto flex size-9 items-center justify-center gap-2.5 rounded-lg text-fg-3 transition-colors duration-150 hover:bg-surface-2 hover:text-fg pointer-coarse:size-11 lg:ml-0 lg:h-9 lg:w-full lg:max-w-sm lg:justify-start lg:border lg:border-border lg:bg-surface lg:px-3 lg:shadow-xs lg:hover:border-border-strong lg:hover:bg-surface"
        >
          <Search className="size-[1.125rem] shrink-0 lg:size-4" aria-hidden="true" />
          <span className="hidden flex-1 truncate text-left text-13 lg:inline">{t('palette.placeholder')}</span>
          <span className="hidden items-center gap-0.5 lg:flex" aria-hidden="true">
            <Kbd>{apple ? '⌘' : 'Ctrl'}</Kbd>
            <Kbd>K</Kbd>
          </span>
        </button>
        <div className="flex items-center gap-2 lg:ml-auto">
          <FleetStatus />
          <UserMenu email={email} onLogout={onLogout} />
        </div>
      </div>
    </header>
  )
}
