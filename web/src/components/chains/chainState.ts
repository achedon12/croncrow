import { CircleAlert, CircleCheck, CircleDashed, Clock, Hourglass, TriangleAlert, type LucideIcon } from 'lucide-react'
import type { ChainState } from '../../lib/types'
import type { Tone } from '../ui/status'

/** How a chain's state shows. */
export const CHAIN_STATE: Record<ChainState, { tone: Tone; icon: LucideIcon }> = {
  idle: { tone: 'neutral', icon: CircleDashed },
  waiting: { tone: 'info', icon: Clock },
  ok: { tone: 'success', icon: CircleCheck },
  missed: { tone: 'danger', icon: Hourglass },
  upstream_failed: { tone: 'warning', icon: CircleAlert },
  after_failure: { tone: 'danger', icon: TriangleAlert },
}

/** The bounds of a chain's window, in minutes (as the server checks them). */
export const CHAIN_WINDOW = { min: 1, max: 7 * 24 * 60 }
