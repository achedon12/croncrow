// The Apprise channel in the demo, like the server (internal/notify/apprise.go,
// docs/alerts.md#apprise): its configuration key, service URLs and password are
// secrets, and a kept secret only goes to the same server.
import type { Channel } from '../lib/types'
import { APPRISE_KEY, appriseUrlsProblem } from '../lib/channels'

const MASK = '••••'

/** The Apprise config keys returned masked (the token is masked like every channel's). */
export const APPRISE_SECRET_KEYS = ['config_key', 'urls', 'password']

function target(value: string | undefined): string {
  try {
    const url = new URL(value ?? '')
    return `${url.protocol}//${url.username}:${url.password}@${url.host}${url.pathname.replace(/\/+$/, '')}${url.search}`
  } catch {
    return ''
  }
}

/** Like netguard.SameTarget: a kept secret only goes to the same scheme, host, port and path. */
export function sameTarget(a: string | undefined, b: string | undefined): boolean {
  if (!a || !b) return !a && !b
  const ta = target(a)
  return ta !== '' && ta === target(b)
}

/** The error of an update that keeps a secret for another URL. */
export const URL_CHANGED = 'the URL changed (scheme, host, port or path): enter the token, header values, key or URLs again'

/**
 * Why an Apprise channel's config is refused, or null. `previous` is the stored config on an update,
 * `config` the one sent with the masked values already restored, `kept` whether one was sent masked.
 */
export function appriseError(config: Record<string, string>, previous: Record<string, string> | undefined, kept: boolean): string | null {
  if (kept && previous && !sameTarget(config.url, previous.url)) return URL_CHANGED
  const key = config.config_key ?? ''
  const urls = config.urls ?? ''
  if (key && urls) return 'give either config_key or urls, not both'
  if (!key && !urls) return 'config_key or urls is required'
  if (key && !APPRISE_KEY.test(key)) return 'config_key must be 1 to 64 letters, digits, - or _'
  if (urls && appriseUrlsProblem(urls)) return 'urls: not Apprise URLs like mailto://… or tgram://…'
  if (urls && config.tag) return 'tag only applies with a config_key'
  if (config.format && config.format !== 'text' && config.format !== 'markdown') return 'format must be text or markdown'
  if (Boolean(config.username) !== Boolean(config.password)) return 'username and password go together'
  return null
}

/** Restores an Apprise channel's masked secrets on an update; says whether one was kept. */
export function restoreAppriseSecrets(config: Record<string, string>, previous: Channel): boolean {
  let kept = false
  for (const key of [...APPRISE_SECRET_KEYS, 'token']) {
    if (config[key] === MASK) {
      config[key] = previous.config[key] ?? ''
      kept = kept || Boolean(config[key])
    }
  }
  return kept
}
