import { useQueryClient } from '@tanstack/react-query'
import { useI18n } from '../i18n/useI18n'
import { useToast } from '../components/ui/toast-context'
import { keys, useTeams } from './queries'
import type { ApprovalHeld, ApprovalRequest } from './types'

/** Whether an action's answer is a request held for four-eyes approval (202) rather than the action done. */
export function isHeld(answer: unknown): answer is ApprovalHeld {
  return typeof answer === 'object' && answer !== null && (answer as { state?: unknown }).state === 'approval_required'
}

/** Whether a team requires a second person for running jobs now, full tracking and deletions (jobs, push checks, hosts, sources). */
export function useRequiresApproval(team: number | null | undefined): boolean {
  const teams = useTeams()
  return team != null && Boolean(teams.data?.find((t) => t.id === team)?.require_approval)
}

/** Says a request now waits for approval, and refreshes the lists of requests. */
export function useApprovalRequested() {
  const { t } = useI18n()
  const toast = useToast()
  const queryClient = useQueryClient()
  return () => {
    void queryClient.invalidateQueries({ queryKey: keys.approvals })
    toast.show(t('approvals.requested'), 'success')
  }
}

/** What a request asks, in words. */
export function useApprovalText() {
  const { t } = useI18n()
  return (a: ApprovalRequest) => {
    switch (a.action) {
      case 'run_now':
        return t('approvals.action.runNow', { target: a.target })
      case 'full_tracking':
        return a.enabled ? t('approvals.action.trackingOn', { target: a.target }) : t('approvals.action.trackingOff', { target: a.target })
      case 'delete_job':
        return t('approvals.action.deleteJob', { target: a.target })
      case 'delete_host':
        return t('approvals.action.deleteHost', { target: a.target })
      case 'delete_source':
        if (a.source_type === 'gitlab_project') return t('approvals.action.deleteGitLabProject', { target: a.target })
        if (a.source_type === 'gitea_repo') return t('approvals.action.deleteGiteaRepo', { target: a.target })
        return t('approvals.action.deleteGitHubRepo', { target: a.target })
    }
  }
}
