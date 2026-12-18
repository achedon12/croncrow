import { useI18n } from '../i18n/useI18n'
import type { Run } from './types'

/** Why an output assertion failed a run, in words; null when none did. */
export function useFailureReason() {
  const { t } = useI18n()
  return (run: Pick<Run, 'failure_reason'>) =>
    run.failure_reason
      ? run.failure_reason.rule === 'missing'
        ? t('run.reason.missing', { pattern: run.failure_reason.pattern })
        : t('run.reason.matched', { pattern: run.failure_reason.pattern })
      : null
}
