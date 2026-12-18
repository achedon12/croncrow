import { useState } from 'react'
import { Link } from 'react-router'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChartColumn } from 'lucide-react'
import { api } from '../../lib/api'
import { errorMessage } from '../../lib/errors'
import { keys, useStats } from '../../lib/queries'
import { useI18n } from '../../i18n/useI18n'
import { Button } from '../ui/Button'
import { useIsAdmin } from '../../lib/session'

/**
 * The one-time notice that anonymous statistics are on: what is sent, a link
 * to the exact request, "Turn off" and "OK". Either answer is stored on the
 * server, so it never shows again, in any browser.
 */
export function StatsNotice() {
  const { t } = useI18n()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const stats = useStats(isAdmin)
  const [off, setOff] = useState(false)
  const answer = useMutation({
    mutationFn: (turnOff: boolean) => (turnOff ? api.setStats(false).then(() => undefined) : api.dismissStats()),
    onSuccess: (_, turnOff) => {
      if (turnOff) setOff(true)
      void queryClient.invalidateQueries({ queryKey: keys.stats })
    },
  })
  if (!isAdmin || (!off && !stats.data?.notice)) return null
  return (
    <aside aria-labelledby="stats-notice-title" className="flex gap-4 rounded-xl border border-border bg-surface p-4 shadow-xs sm:p-5">
      <span aria-hidden="true" className="hidden size-10 shrink-0 place-items-center rounded-lg bg-surface-2 text-fg-3 sm:grid">
        <ChartColumn className="size-5" />
      </span>
      <div className="min-w-0 flex-1 space-y-3">
        <div>
          <h2 id="stats-notice-title" className="text-sm font-semibold text-fg">
            {t('stats.title')}
          </h2>
          <p role="status" className="mt-1 max-w-prose text-sm text-fg-3">
            {off ? t('stats.noticeOff') : t('stats.notice')}
          </p>
        </div>
        {!off ? (
          <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
            <Button variant="primary" size="sm" loading={answer.isPending && answer.variables === false} disabled={answer.isPending} onClick={() => answer.mutate(false)}>
              {t('stats.ok')}
            </Button>
            <Button size="sm" loading={answer.isPending && answer.variables === true} disabled={answer.isPending} onClick={() => answer.mutate(true)}>
              {t('stats.turnOff')}
            </Button>
            <Link to="/settings?tab=server#stats" className="text-13 font-medium text-accent-text hover:underline sm:ml-1">
              {t('stats.details')}
            </Link>
          </div>
        ) : null}
        {answer.isError ? <p className="text-13 text-danger">{errorMessage(answer.error, t)}</p> : null}
      </div>
    </aside>
  )
}
