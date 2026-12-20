import type { MessageKey } from '../i18n/en'
import type { SsoError } from './types'

/**
 * What each single sign-on error code says. The code is all the interface
 * takes from the address: no text from the identity provider is shown.
 */
const SSO_ERRORS: Record<SsoError, MessageKey> = {
  unavailable: 'login.ssoError.unavailable',
  expired: 'login.ssoError.expired',
  denied: 'login.ssoError.denied',
  failed: 'login.ssoError.failed',
  unverified: 'login.ssoError.unverified',
  not_allowed: 'login.ssoError.not_allowed',
  no_account: 'login.ssoError.no_account',
  link_required: 'login.ssoError.link_required',
  identity_taken: 'login.ssoError.identity_taken',
  rate_limited: 'login.rateLimited',
  disabled: 'login.ssoError.disabled',
}

/** The message for an `sso_error` code; an unknown one gets the generic message. */
export function ssoErrorKey(code: string | null): MessageKey | null {
  if (!code) return null
  return Object.hasOwn(SSO_ERRORS, code) ? SSO_ERRORS[code as SsoError] : 'login.ssoError.failed'
}

/** Leaves the app for an address outside it (the identity provider). */
export function leaveTo(url: string) {
  window.location.assign(url)
}
