import {
  CalendarClock,
  ChartSpline,
  CircleAlert,
  CircleCheck,
  CircleDashed,
  CircleHelp,
  Clock3,
  Container,
  Eye,
  FilePenLine,
  FolderCog,
  Gauge,
  HardDrive,
  Hexagon,
  Hourglass,
  Link2,
  LoaderCircle,
  RadioTower,
  Rocket,
  RotateCcw,
  ServerOff,
  ShipWheel,
  Snowflake,
  Target,
  Timer,
  type LucideIcon,
} from 'lucide-react'
import { GitHubMark } from './GitHubMark'
import { GitLabMark } from './GitLabMark'
import { GiteaMark } from './GiteaMark'
import type { AlertKind, IncidentStatus, JobStatus, JobType, RunStatus } from '../../lib/types'

export type Tone = 'success' | 'danger' | 'warning' | 'info' | 'neutral' | 'accent'

export const toneText: Record<Tone, string> = {
  success: 'text-success',
  danger: 'text-danger',
  warning: 'text-warning',
  info: 'text-info',
  neutral: 'text-fg-3',
  accent: 'text-accent-text',
}

/** Soft background and text colour of a pill. */
export const toneSoft: Record<Tone, string> = {
  success: 'bg-success-soft text-success',
  danger: 'bg-danger-soft text-danger',
  warning: 'bg-warning-soft text-warning',
  info: 'bg-info-soft text-info',
  neutral: 'bg-surface-2 text-fg-2',
  accent: 'bg-accent-soft text-accent-text',
}

/** Solid fill, for ticks, dots and bars. */
export const toneFill: Record<Tone, string> = {
  success: 'bg-success',
  danger: 'bg-danger',
  warning: 'bg-warning',
  info: 'bg-info',
  neutral: 'bg-fg-3',
  accent: 'bg-accent',
}

export const JOB_STATUS: Record<JobStatus, { tone: Tone; icon: LucideIcon }> = {
  ok: { tone: 'success', icon: CircleCheck },
  failing: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warning', icon: Hourglass },
  running: { tone: 'info', icon: LoaderCircle },
  unknown: { tone: 'neutral', icon: CircleHelp },
}

export const RUN_STATUS: Record<RunStatus, { tone: Tone; icon: LucideIcon }> = {
  success: { tone: 'success', icon: CircleCheck },
  failed: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warning', icon: Hourglass },
  running: { tone: 'info', icon: LoaderCircle },
  unknown: { tone: 'neutral', icon: CircleDashed },
}

export const TYPE_ICON: Record<JobType, LucideIcon> = {
  cron: Clock3,
  anacron: RotateCcw,
  'run-parts': FolderCog,
  timer: Timer,
  'k8s-cronjob': ShipWheel,
  ofelia: Container,
  schtask: CalendarClock,
  launchd: Rocket,
  nomad: Hexagon,
  push: RadioTower,
  github: GitHubMark,
  gitlab: GitLabMark,
  gitea: GiteaMark,
}

export const ALERT_KIND: Record<AlertKind, { tone: Tone; icon: LucideIcon }> = {
  failure: { tone: 'danger', icon: CircleAlert },
  missed: { tone: 'warning', icon: Hourglass },
  host_offline: { tone: 'danger', icon: ServerOff },
  recovered: { tone: 'success', icon: CircleCheck },
  duration: { tone: 'warning', icon: Gauge },
  chain: { tone: 'danger', icon: Link2 },
  schedule_changed: { tone: 'info', icon: FilePenLine },
  disk_space: { tone: 'warning', icon: HardDrive },
  duration_anomaly: { tone: 'warning', icon: ChartSpline },
  slo: { tone: 'warning', icon: Target },
  freeze: { tone: 'info', icon: Snowflake },
}

export const INCIDENT_STATUS: Record<IncidentStatus, { tone: Tone; icon: LucideIcon }> = {
  open: { tone: 'danger', icon: CircleAlert },
  acknowledged: { tone: 'warning', icon: Eye },
  resolved: { tone: 'success', icon: CircleCheck },
}
