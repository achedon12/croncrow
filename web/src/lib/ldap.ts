import type { MessageKey } from '../i18n/en'
import type { LdapError } from './types'

/**
 * What each LDAP sign-in refusal says, by the code of the answer. The
 * directory's own messages are never shown.
 */
const LDAP_ERRORS: Record<LdapError, MessageKey> = {
  not_allowed: 'login.ssoError.not_allowed',
  no_account: 'login.ssoError.no_account',
  link_required: 'ldap.error.linkRequired',
  identity_taken: 'ldap.error.identityTaken',
  no_email: 'ldap.error.noEmail',
  disabled: 'login.ssoError.disabled',
}

/** The message for a refusal code; an unknown one gets the generic message. */
export function ldapErrorKey(code: string | null): MessageKey {
  return code && Object.hasOwn(LDAP_ERRORS, code) ? LDAP_ERRORS[code as LdapError] : 'ldap.error.failed'
}
