import { useRouteError } from 'react-router'
import { ErrorState } from './components/ui/States'

/** Last-resort boundary for render errors, so a bug never leaves a blank page. */
export function RouteError() {
  const error = useRouteError()
  return <ErrorState error={error} onRetry={() => window.location.reload()} className="min-h-dvh justify-center" />
}
