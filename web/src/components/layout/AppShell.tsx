import { useCallback, useEffect, useRef, useState } from 'react'
import { Navigate, Outlet, useLocation, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError, onUnauthorized, setCsrfToken } from '../../lib/api'
import { keys } from '../../lib/queries'
import { useSession, useSetupStatus } from '../../lib/session'
import { TwoFactorPanel } from '../../pages/settings/TwoFactorPanel'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { ErrorState } from '../ui/States'
import { CrowMark, Wordmark } from '../Logo'
import { Button } from '../ui/Button'
import { LogOut } from 'lucide-react'
import { Sidebar } from './Sidebar'
import { TopBar } from './TopBar'
import { BottomNav, MoreSheet } from './MobileNav'
import { CommandPalette } from './CommandPalette'
import { SilenceBanner } from './SilenceBanner'
import { ShortcutPending, ShortcutsHelp } from './KeyboardShortcuts'
import { useKeyboardShortcuts } from './useKeyboardShortcuts'

const SIDEBAR_KEY = 'croncrow.sidebar'

export function FullPageLoader() {
  const { t } = useI18n()
  return (
    <div role="status" className="grid min-h-dvh place-items-center">
      <CrowMark className="size-10 text-fg-3 motion-safe:animate-[pulse-dot_1.4s_ease-in-out_infinite]" />
      <span className="sr-only">{t('common.loading')}</span>
    </div>
  )
}

function useLogout() {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  return useCallback(async () => {
    try {
      await api.logout()
    } catch {
      // Signed out locally either way.
    }
    setCsrfToken(null)
    queryClient.clear()
    navigate('/login', { replace: true })
  }, [navigate, queryClient])
}

function savedCollapsed() {
  try {
    return localStorage.getItem(SIDEBAR_KEY) === 'collapsed'
  } catch {
    return false
  }
}

/** The signed-in layout: sidebar and top bar on wide screens, top bar and bottom bar on small ones. */
export function AppShell() {
  const { t } = useI18n()
  const location = useLocation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const session = useSession(setup.data?.needed === false)
  const logout = useLogout()
  const [moreOpen, setMoreOpen] = useState(false)
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [helpOpen, setHelpOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(savedCollapsed)
  const mainRef = useRef<HTMLElement>(null)
  const firstRender = useRef(true)
  const here = useRef(location)
  useEffect(() => {
    here.current = location
  }, [location])

  useEffect(() => {
    onUnauthorized(() => {
      queryClient.removeQueries({ queryKey: keys.session })
      const next = here.current.pathname + here.current.search
      navigate(`/login?expired=1&next=${encodeURIComponent(next)}`, { replace: true })
    })
    return () => onUnauthorized(null)
  }, [navigate, queryClient])

  // ⌘K / Ctrl+K opens the command palette from anywhere.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setPaletteOpen((open) => !open)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // Move focus to the page on navigation so screen readers announce it.
  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false
      return
    }
    setMoreOpen(false)
    mainRef.current?.focus({ preventScroll: true })
  }, [location.pathname])

  const toggleSidebar = () =>
    setCollapsed((value) => {
      try {
        localStorage.setItem(SIDEBAR_KEY, value ? 'expanded' : 'collapsed')
      } catch {
        // Not persisted.
      }
      return !value
    })

  const closePalette = useCallback(() => setPaletteOpen(false), [])
  const openHelp = useCallback(() => setHelpOpen(true), [])
  const shortcuts = useKeyboardShortcuts({ onHelp: openHelp, onPalette: () => setPaletteOpen(true) })

  if (setup.isPending || (setup.data?.needed === false && session.isPending)) return <FullPageLoader />
  if (setup.isError) return <ErrorState error={setup.error} onRetry={() => setup.refetch()} className="min-h-dvh justify-center" />
  if (setup.data?.needed) return <Navigate to="/setup" replace />
  if (session.isError) {
    if (session.error instanceof ApiError && session.error.status === 401) {
      const next = location.pathname + location.search
      return <Navigate to={next === '/' ? '/login' : `/login?next=${encodeURIComponent(next)}`} replace />
    }
    return <ErrorState error={session.error} onRetry={() => session.refetch()} className="min-h-dvh justify-center" />
  }

  const email = session.data?.email

  if (session.data?.two_factor_setup_required) {
    // Nothing else answers until a second factor is set up.
    return (
      <div className="min-h-dvh px-4 py-8 sm:py-14">
        <div className="mx-auto max-w-2xl space-y-6">
          <div className="flex items-center justify-between gap-3">
            <Wordmark />
            <Button variant="ghost" size="sm" onClick={logout} icon={<LogOut className="size-4" aria-hidden="true" />}>
              {t('twoFactor.signOut')}
            </Button>
          </div>
          <div>
            <h1 className="text-xl font-semibold tracking-tight text-fg">{t('twoFactor.requiredTitle')}</h1>
            <p className="mt-1 text-sm text-fg-2">{t('twoFactor.requiredLead')}</p>
          </div>
          <TwoFactorPanel />
        </div>
      </div>
    )
  }

  return (
    <div data-shell="" className={cn('min-h-dvh transition-[padding] duration-200 ease-out', collapsed ? 'lg:pl-16' : 'lg:pl-60')}>
      <a
        href="#main"
        className="sr-only z-50 rounded-lg bg-accent px-4 py-2 font-medium text-accent-fg focus:not-sr-only focus:fixed focus:left-4 focus:top-4"
      >
        {t('app.skip')}
      </a>
      <Sidebar collapsed={collapsed} onToggle={toggleSidebar} />
      <TopBar email={email} onLogout={logout} onSearch={() => setPaletteOpen(true)} />
      <main
        id="main"
        ref={mainRef}
        tabIndex={-1}
        className="mx-auto w-full max-w-[90rem] px-4 pt-6 pb-[calc(6rem+env(safe-area-inset-bottom))] outline-none sm:px-6 lg:px-8 lg:pt-8 lg:pb-16"
      >
        <SilenceBanner />
        <Outlet />
      </main>
      <BottomNav onMore={() => setMoreOpen(true)} moreOpen={moreOpen} />
      <MoreSheet open={moreOpen} onClose={() => setMoreOpen(false)} email={email} onLogout={logout} />
      <CommandPalette open={paletteOpen} onClose={closePalette} onShortcuts={openHelp} />
      <ShortcutsHelp open={helpOpen} onClose={() => setHelpOpen(false)} />
      <ShortcutPending pending={shortcuts.pending} />
    </div>
  )
}
