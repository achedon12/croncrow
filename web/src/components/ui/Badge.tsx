import type { ReactNode } from 'react'
import { BellOff, Server, ServerOff, type LucideIcon } from 'lucide-react'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import { ALERT_KIND, JOB_STATUS, RUN_STATUS, TYPE_ICON, type Tone } from './status'
import type { AlertKind, HostStatus, JobStatus, JobType, RunStatus } from '../../lib/types'

const tones: Record<Tone, string> = {
  ok: 'bg-ok-soft text-ok',
  danger: 'bg-danger-soft text-danger',
  warn: 'bg-warn-soft text-warn',
  info: 'bg-info-soft text-info',
  neutral: 'bg-neutral-soft text-neutral',
  accent: 'bg-accent-soft text-link',
}

interface BadgeProps {
  tone: Tone
  icon?: LucideIcon
  children: ReactNode
  className?: string
  spin?: boolean
}

/** A status pill: colour is always paired with an icon and a word. */
export function Badge({ tone, icon: Icon, children, className, spin }: BadgeProps) {
  return (
    <span
      className={cn(
        'inline-flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-full px-2 text-xs font-medium',
        tones[tone],
        className,
      )}
    >
      {Icon ? <Icon className={cn('size-3.5', spin && 'motion-safe:animate-spin')} aria-hidden="true" strokeWidth={2.25} /> : null}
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

export function HostStatusBadge({ status }: { status: HostStatus }) {
  const { t } = useI18n()
  return status === 'online' ? (
    <Badge tone="ok" icon={Server}>
      {t('host.online')}
    </Badge>
  ) : (
    <Badge tone="danger" icon={ServerOff}>
      {t('host.offline')}
    </Badge>
  )
}

/** Job type: neutral, outlined, so it never competes with the status colours. */
export function TypeBadge({ type, className }: { type: JobType; className?: string }) {
  const { t } = useI18n()
  const Icon = TYPE_ICON[type]
  return (
    <span
      className={cn(
        'inline-flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-md border border-line px-1.5 text-xs font-medium text-muted',
        className,
      )}
    >
      <Icon className="size-3.5" aria-hidden="true" />
      {t(`type.${type}`)}
    </span>
  )
}

export function MutedBadge() {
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

