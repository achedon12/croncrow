import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useDocumentTitle } from '../../lib/useDocumentTitle'
import { localTimeZone } from '../../lib/timezones'
import { useI18n } from '../../i18n/useI18n'
import { PageHeader } from '../../components/ui/PageHeader'
import { CronHelper } from '../../components/cron/CronHelper'

/** What the page opens with when the link names no expression. */
const DEFAULT_EXPRESSION = '30 2 * * *'

/** The cron helper on its own page; the expression and the zone live in the address, to share it. */
export function CronToolPage() {
  const { t } = useI18n()
  useDocumentTitle(t('cron.title'))
  const [params, setParams] = useSearchParams()
  // The page keeps its own state, the address follows: a router update is
  // asynchronous, and a field must not wait for it while one types.
  const [expression, setExpression] = useState(() => params.get('expr') ?? DEFAULT_EXPRESSION)
  const [timezone, setTimezone] = useState(() => params.get('tz') ?? localTimeZone())
  useEffect(() => {
    setParams(
      (current) => {
        const next = new URLSearchParams(current)
        next.set('expr', expression)
        next.set('tz', timezone)
        return next
      },
      { replace: true },
    )
  }, [expression, timezone, setParams])
  return (
    <>
      <PageHeader title={t('cron.title')} lead={t('cron.lead')} />
      <div className="max-w-4xl">
        <CronHelper
          expression={expression}
          timezone={timezone}
          onExpressionChange={setExpression}
          onTimezoneChange={setTimezone}
        />
      </div>
    </>
  )
}
