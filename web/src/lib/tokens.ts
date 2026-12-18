import type { EnrollmentToken } from './types'

export const EXPIRY_CHOICES = ['1', '24', '168', '720', 'never'] as const
export const DEFAULT_EXPIRY = '1'
export const MAX_USES = 1000
export type Expiry = (typeof EXPIRY_CHOICES)[number]

export type TokenState = 'active' | 'revoked' | 'expired' | 'used'

export function tokenState(token: EnrollmentToken, now: Date): TokenState {
  if (token.revoked) return 'revoked'
  if (token.expired || (token.expires_at && new Date(token.expires_at).getTime() <= now.getTime())) return 'expired'
  if (token.uses && token.used_count >= token.uses) return 'used'
  return 'active'
}
