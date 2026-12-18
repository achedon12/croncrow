import type { EnrollmentToken } from './types'

export const EXPIRY_CHOICES = ['1', '24', '168', '720', 'never'] as const
export type Expiry = (typeof EXPIRY_CHOICES)[number]

export type TokenState = 'active' | 'revoked' | 'expired'

export function tokenState(token: EnrollmentToken, now: Date): TokenState {
  if (token.revoked) return 'revoked'
  if (token.expired || (token.expires_at && new Date(token.expires_at).getTime() <= now.getTime())) return 'expired'
  return 'active'
}
