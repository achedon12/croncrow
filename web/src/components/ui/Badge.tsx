import type { ReactNode } from 'react'
import { BellOff, CirclePause, type LucideIcon } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { ALERT_KIND, JOB_STATUS, RUN_STATUS, TYPE_ICON, toneSoft, type Tone } from './status'
import type { AlertKind, HostStatus, JobStatus, JobType, RunStatus } from '../../lib/types'

interface BadgeProps {
  tone: Tone
  icon?: LucideIcon
  children: ReactNode
  className?: string
  spin?: boolean
}

/** A status pill: colour always comes with an icon and a word. */
export function Badge({ tone, icon: Icon, children, className, spin }: BadgeProps) {
  return (
    <span
      className={cn(
        'inline-flex h-[1.375rem] shrink-0 items-center gap-1 whitespace-nowrap rounded-full pl-1.5 pr-2 text-xs font-medium',
        !Icon && 'pl-2',
        toneSoft[tone],
        className,
      )}
    >
      {Icon ? <Icon className={cn('size-3.5 shrink-0', spin && 'motion-safe:animate-spin')} aria-hidden="true" strokeWidth={2.25} /> : null}
      {children}
    </span>
  )
}

export function JobStatusBadge({ status, className }: { status: JobStatus; className?: string }) {
  const { t } = useI18n()
  const { tone, icon } = JOB_STATUS[status]
  return (
    <Badge tone={tone} icon={icon} spin={status === 'running'} className={className}>
      {t(`status.${status}`)}
    </Badge>
  )
}

export function RunStatusBadge({ status, className }: { status: RunStatus; className?: string }) {
  const { t } = useI18n()
  const { tone, icon } = RUN_STATUS[status]
  return (
    <Badge tone={tone} icon={icon} spin={status === 'running'} className={className}>
      {t(`run.${status}`)}
    </Badge>
  )
}

/** Online with a live dot, offline in red. */
export function HostStatusBadge({ status, className }: { status: HostStatus; className?: string }) {
  const { t } = useI18n()
  const online = status === 'online'
  return (
    <span
      className={cn(
        'inline-flex h-[1.375rem] shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2 text-xs font-medium',
        online ? toneSoft.success : toneSoft.danger,
        className,
      )}
    >
      <span aria-hidden="true" className="relative grid size-2 place-items-center">
        <span className={cn('size-2 rounded-full', online ? 'bg-success' : 'bg-danger')} />
        {online ? <span className="absolute inset-0 rounded-full bg-success opacity-40 motion-safe:animate-ping [animation-duration:2.4s]" /> : null}
      </span>
      {online ? t('host.online') : t('host.offline')}
    </span>
  )
}

/** Job type: quiet and outlined, so it never competes with status colours. */
export function TypeTag({ type, className, iconOnly }: { type: JobType; className?: string; iconOnly?: boolean }) {
  const { t } = useI18n()
  const Icon = TYPE_ICON[type]
  return (
    <span
      title={iconOnly ? t(`type.${type}`) : undefined}
      className={cn(
        'inline-flex h-[1.375rem] shrink-0 items-center gap-1 whitespace-nowrap rounded-md border border-border px-1.5 text-xs font-medium text-fg-2',
        className,
      )}
    >
      <Icon className="size-3.5 shrink-0 text-fg-3" aria-hidden="true" />
      <span className={iconOnly ? 'sr-only' : undefined}>{t(`type.${type}`)}</span>
    </span>
  )
}

/**
 * A suspended Kubernetes CronJob, a disabled Windows task or launchd job,
 * or a stopped Nomad job: nothing starts until it is resumed.
 */
export function SuspendedTag({ type }: { type: JobType }) {
  const { t } = useI18n()
  return (
    <Badge tone="neutral" icon={CirclePause}>
      {t(type === 'schtask' || type === 'launchd' || type === 'github' || type === 'gitlab' || type === 'gitea' ? 'job.disabled' : type === 'nomad' ? 'nomad.stopped' : 'job.suspended')}
    </Badge>
  )
}

export function MutedTag() {
  const { t } = useI18n()
  return (
    <Badge tone="neutral" icon={BellOff}>
      {t('status.muted')}
    </Badge>
  )
}

export function AlertKindBadge({ kind }: { kind: AlertKind }) {
  const { t } = useI18n()
  const { tone, icon } = ALERT_KIND[kind]
  return (
    <Badge tone={tone} icon={icon}>
      {t(`alerts.kind.${kind}`)}
    </Badge>
  )
}

/** A keyboard key, as in "⌘ K". */
export function Kbd({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <kbd
      className={cn(
        'inline-flex h-5 min-w-5 items-center justify-center rounded border border-border bg-surface px-1 font-sans text-[0.6875rem] font-medium text-fg-3 shadow-[0_1px_0_var(--border)]',
        className,
      )}
    >
      {children}
    </kbd>
  )
}
