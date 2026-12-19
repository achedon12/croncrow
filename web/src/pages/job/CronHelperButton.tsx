import { useState } from 'react'
import { SquareFunction } from 'lucide-react'
import { useI18n } from '../../i18n/useI18n'
import type { JobDetail } from '../../lib/types'
import { Button, ButtonLink } from '../../components/ui/Button'
import { Dialog } from '../../components/ui/Dialog'
import { CronHelper } from '../../components/cron/CronHelper'

/** Opens the cron helper on the job's expression and time zone; the job itself is not changed. */
export function CronHelperButton({ job }: { job: JobDetail }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [timezone, setTimezone] = useState(job.timezone || 'UTC')
  const link = `/tools/cron?${new URLSearchParams({ expr: job.schedule, tz: timezone })}`
  return (
    <>
      <Button size="xs" variant="ghost" icon={<SquareFunction className="size-3.5" aria-hidden="true" />} onClick={() => setOpen(true)}>
        {t('cron.explain')}
      </Button>
      <Dialog
        open={open}
        onClose={() => setOpen(false)}
        size="lg"
        title={t('cron.dialogTitle')}
        description={t('cron.dialogLead')}
        footer={
          <>
            <Button onClick={() => setOpen(false)}>{t('common.close')}</Button>
            <ButtonLink to={link} variant="primary">
              {t('cron.openTool')}
            </ButtonLink>
          </>
        }
      >
        {open ? <CronHelper expression={job.schedule} timezone={timezone} onTimezoneChange={setTimezone} /> : null}
      </Dialog>
    </>
  )
}
