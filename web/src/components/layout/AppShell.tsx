import { useEffect, useRef, useState } from 'react'
import { Menu } from 'lucide-react'
import { Link, Navigate, Outlet, useLocation, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { api, ApiError, onUnauthorized, setCsrfToken } from '../../lib/api'
import { keys } from '../../lib/queries'
import { useSession, useSetupStatus } from '../../lib/session'
import { useI18n } from '../../i18n/useI18n'
import { IconButton } from '../ui/Button'
import { ErrorState } from '../ui/States'
import { Spinner } from '../ui/Spinner'
import { Wordmark } from '../Logo'
import { MobileDrawer } from './MobileDrawer'
import { NavFooter, NavLinks } from './Nav'

export function FullPageLoader() {
  const { t } = useI18n()
  return (
    <div role="status" className="grid min-h-dvh place-items-center text-muted">
      <Spinner className="size-6" />
      <span className="sr-only">{t('common.loading')}</span>
    </div>
  )
}

function useLogout() {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [pending, setPending] = useState(false)
  const logout = async () => {
    setPending(true)
    try {
      await api.logout()
    } catch {
      // Signed out locally either way.
    }
    setCsrfToken(null)
    queryClient.clear()
    setPending(false)
    navigate('/login', { replace: true })
  }
  return { logout, pending }
}

/** The signed-in layout: sidebar on wide screens, top bar and drawer on small ones. */
export function AppShell() {
  const { t } = useI18n()
  const location = useLocation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const setup = useSetupStatus()
  const session = useSession(setup.data?.needed === false)
  const { logout, pending } = useLogout()
  const [drawerOpen, setDrawerOpen] = useState(false)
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

  // Move focus to the page on navigation so screen readers announce it.
  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false
      return
    }
    setDrawerOpen(false)
    mainRef.current?.focus({ preventScroll: true })
  }, [location.pathname])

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

  return (
    <div className="min-h-dvh lg:pl-64">
      <a
        href="#main"
        className="sr-only z-50 rounded-lg bg-accent px-4 py-2 font-medium text-on-accent focus:not-sr-only focus:fixed focus:left-4 focus:top-4"
      >
        {t('app.skip')}
      </a>

      <aside className="fixed inset-y-0 left-0 z-30 hidden w-64 flex-col border-r border-line bg-surface lg:flex">
        <div className="flex h-16 shrink-0 items-center px-6">
          <Link to="/" className="rounded-md" aria-label={t('nav.overview')}>
            <Wordmark />
          </Link>
        </div>
        <div className="flex min-h-0 flex-1 flex-col justify-between overflow-y-auto px-3 pb-4 pt-2">
          <NavLinks />
          <NavFooter email={email} onLogout={logout} loggingOut={pending} />
        </div>
      </aside>

      <header className="sticky top-0 z-20 flex h-14 items-center gap-2 border-b border-line bg-surface/90 px-2 pt-[env(safe-area-inset-top)] backdrop-blur supports-[backdrop-filter]:bg-surface/80 lg:hidden">
        <IconButton
          label={t('nav.open')}
          aria-expanded={drawerOpen}
          aria-controls="mobile-nav"
          onClick={() => setDrawerOpen(true)}
        >
          <Menu className="size-5" aria-hidden="true" />
        </IconButton>
        <Link to="/" className="rounded-md" aria-label={t('nav.overview')}>
          <Wordmark />
        </Link>
      </header>

      <MobileDrawer open={drawerOpen} onClose={() => setDrawerOpen(false)}>
        <NavLinks onNavigate={() => setDrawerOpen(false)} />
        <div className="mt-6">
          <NavFooter email={email} onLogout={logout} loggingOut={pending} />
        </div>
      </MobileDrawer>

      <main
        id="main"
        ref={mainRef}
        tabIndex={-1}
        className="mx-auto w-full max-w-6xl px-4 pb-16 pt-6 outline-none sm:px-6 sm:pt-8 lg:px-10 lg:pt-10"
      >
        <Outlet />
      </main>
    </div>
  )
}
