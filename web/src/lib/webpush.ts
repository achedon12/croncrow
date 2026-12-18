// Web push in this browser: the service worker, the permission and the
// PushManager subscription. The server side lives in /api/push.

/** What this browser can do: `ok`, or why it can't receive notifications. */
export type PushSupport = 'ok' | 'unsupported' | 'insecure' | 'ios-install'

/** The subscription as the server takes it (PushSubscription.toJSON()). */
export interface PushSubscriptionBody {
  endpoint: string
  keys: { p256dh: string; auth: string }
}

/** Notifications were not allowed when asked. */
export class PushPermissionError extends Error {
  readonly permission: NotificationPermission

  constructor(permission: NotificationPermission) {
    super(`notification permission: ${permission}`)
    this.name = 'PushPermissionError'
    this.permission = permission
  }
}

export interface PushBrowser {
  support(): PushSupport
  permission(): NotificationPermission
  /** The endpoint this browser is subscribed with, if any. */
  endpoint(): Promise<string | null>
  /** Asks for the permission and subscribes with the server's key. */
  subscribe(publicKey: string): Promise<PushSubscriptionBody>
  /** Ends the browser's subscription and returns its endpoint. */
  unsubscribe(): Promise<string | null>
}

/** iPhone and iPad, iPadOS included (it says it is a Mac with a touch screen). */
function isIOS() {
  return /iPad|iPhone|iPod/.test(navigator.userAgent) || (/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1)
}

/** Started from the home screen or as an installed app. */
export function isStandalone() {
  const nav = navigator as Navigator & { standalone?: boolean }
  return nav.standalone === true || Boolean(window.matchMedia?.('(display-mode: standalone)').matches)
}

export function pushSupport(): PushSupport {
  if (typeof window === 'undefined') return 'unsupported'
  // Safari on iOS and iPadOS 16.4+ offers push to home screen apps only.
  if (isIOS() && !isStandalone()) return 'ios-install'
  if (!window.isSecureContext) return 'insecure'
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) return 'unsupported'
  return 'ok'
}

export function base64UrlToBytes(value: string): Uint8Array<ArrayBuffer> {
  const base64 = value.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(value.length / 4) * 4, '=')
  const raw = atob(base64)
  const bytes = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i)
  return bytes
}

function sameKey(current: ArrayBuffer | null | undefined, wanted: Uint8Array) {
  if (!current) return false
  const bytes = new Uint8Array(current)
  return bytes.length === wanted.length && bytes.every((b, i) => b === wanted[i])
}

/** Registers the service worker in production builds (not in the mock demo, where MSW has the scope). */
export function registerServiceWorker() {
  if (!import.meta.env.PROD || import.meta.env.MODE === 'mock' || !('serviceWorker' in navigator)) return
  // After the page has loaded, so the worker's first downloads don't compete with it.
  const register = () => void navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch(() => undefined)
  if (document.readyState === 'complete') register()
  else window.addEventListener('load', register, { once: true })
}

async function readyRegistration() {
  if (!(await navigator.serviceWorker.getRegistration('/'))) await navigator.serviceWorker.register('/sw.js', { scope: '/' })
  return navigator.serviceWorker.ready
}

function toBody(subscription: PushSubscription): PushSubscriptionBody {
  const json = subscription.toJSON()
  return { endpoint: subscription.endpoint, keys: { p256dh: json.keys?.p256dh ?? '', auth: json.keys?.auth ?? '' } }
}

const browserPush: PushBrowser = {
  support: pushSupport,
  permission: () => ('Notification' in window ? Notification.permission : 'denied'),
  async endpoint() {
    if (pushSupport() !== 'ok') return null
    const registration = await navigator.serviceWorker.getRegistration('/')
    const subscription = await registration?.pushManager.getSubscription()
    return subscription?.endpoint ?? null
  },
  async subscribe(publicKey) {
    // Asked first, while the click still counts as a user gesture.
    const permission = await Notification.requestPermission()
    if (permission !== 'granted') throw new PushPermissionError(permission)
    const registration = await readyRegistration()
    const key = base64UrlToBytes(publicKey)
    const existing = await registration.pushManager.getSubscription()
    if (existing && sameKey(existing.options.applicationServerKey, key)) return toBody(existing)
    // Made with another key: the browser refuses a second subscription until it is gone.
    if (existing) await existing.unsubscribe()
    return toBody(await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }))
  },
  async unsubscribe() {
    const registration = await navigator.serviceWorker.getRegistration('/')
    const subscription = await registration?.pushManager.getSubscription()
    if (!subscription) return null
    await subscription.unsubscribe()
    return subscription.endpoint
  },
}

// The mock demo has no push service: a pretend subscription kept in localStorage.
const DEMO_KEY = 'croncrow.mock.push'
const demoPush: PushBrowser = {
  support: () => 'ok',
  permission: () => (localStorage.getItem(DEMO_KEY) ? 'granted' : 'default'),
  endpoint: async () => localStorage.getItem(DEMO_KEY),
  async subscribe() {
    const id = crypto.getRandomValues(new Uint8Array(12)).reduce((s, b) => s + b.toString(16).padStart(2, '0'), '')
    const endpoint = localStorage.getItem(DEMO_KEY) ?? `https://push.example.com/demo/${id}`
    localStorage.setItem(DEMO_KEY, endpoint)
    // A valid-looking P-256 point and a 16-byte secret.
    return { endpoint, keys: { p256dh: `B${'A'.repeat(86)}`, auth: 'A'.repeat(22) } }
  },
  async unsubscribe() {
    const endpoint = localStorage.getItem(DEMO_KEY)
    localStorage.removeItem(DEMO_KEY)
    return endpoint
  },
}

export function getPushBrowser(): PushBrowser {
  return import.meta.env.MODE === 'mock' ? demoPush : browserPush
}
