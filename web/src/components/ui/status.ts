import {
  CircleAlert,
  CircleCheck,
  CircleDashed,
  CircleHelp,
  Clock3,

  FolderCog,
  Hourglass,
  LoaderCircle,
  RotateCcw,
  ServerOff,

  Timer,
  type LucideIcon,
} from 'lucide-react'
import type { AlertKind, JobStatus, JobType, RunStatus } from '../../lib/types'

export type Tone = 'ok' | 'danger' | 'warn' | 'info' | 'neutral' | 'accent'

export const toneText: Record<Tone, string> = {
  ok: 'text-ok',
  danger: 'text-danger',
  warn: 'text-warn',
  info: 'text-info',
  neutral: 'text-neutral',
  accent: 'text-link',
}

export const JOB_STATUS: Record<JobStatus, { tone: Tone; icon: LucideIcon }> = {
  ok: { tone: 'ok', icon: CircleCheck },
  failing: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warn', icon: Hourglass },
  running: { tone: 'info', icon: LoaderCircle },
  unknown: { tone: 'neutral', icon: CircleHelp },
}

export const RUN_STATUS: Record<RunStatus, { tone: Tone; icon: LucideIcon }> = {
  success: { tone: 'ok', icon: CircleCheck },
  failed: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warn', icon: Hourglass },
  running: { tone: 'info', icon: LoaderCircle },
  unknown: { tone: 'neutral', icon: CircleDashed },
}

export const TYPE_ICON: Record<JobType, LucideIcon> = {
  cron: Clock3,
  anacron: RotateCcw,
  'run-parts': FolderCog,
  timer: Timer,
}

export const ALERT_KIND: Record<AlertKind, { tone: Tone; icon: LucideIcon }> = {
  failure: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warn', icon: Hourglass },
  host_offline: { tone: 'danger', icon: ServerOff },
  recovered: { tone: 'ok', icon: CircleCheck },
}
