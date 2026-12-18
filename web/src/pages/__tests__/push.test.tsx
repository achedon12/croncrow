import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderApp } from '../../test/render'
import { db } from '../../test/server'
import { MOCK_VAPID_KEY } from '../../mocks/handlers'

const ENDPOINT = 'https://fcm.googleapis.com/fcm/send/this-browser'

interface FakeSubscription {
  endpoint: string
  options: { applicationServerKey: ArrayBuffer }
  toJSON: () => { endpoint: string; keys: { p256dh: string; auth: string } }
  unsubscribe: () => Promise<boolean>
}

/** Fakes what a browser offers for web push: Notification, the service worker and PushManager. */
function fakeBrowser(options: { permission?: NotificationPermission; answer?: NotificationPermission; secure?: boolean; userAgent?: string } = {}) {
  let subscription: FakeSubscription | null = null
  const makeSubscription = (key: Uint8Array): FakeSubscription => ({
    endpoint: ENDPOINT,
    options: { applicationServerKey: key.slice().buffer },
    toJSON: () => ({ endpoint: ENDPOINT, keys: { p256dh: `B${'q'.repeat(86)}`, auth: 'a'.repeat(22) } }),
    unsubscribe: vi.fn(async () => {
      subscription = null
      return true
    }),
  })
  const pushManager = {
    getSubscription: vi.fn(async () => subscription),
    subscribe: vi.fn(async ({ applicationServerKey }: { applicationServerKey: Uint8Array }) => {
      subscription = makeSubscription(applicationServerKey)
      return subscription
    }),
  }
  let registered = false
  const registration = { pushManager }
  const serviceWorker = {
    getRegistration: vi.fn(async () => (registered ? registration : undefined)),
    register: vi.fn(async () => {
      registered = true
      return registration
    }),
    get ready() {
      return Promise.resolve(registration)
    },
  }
  const notification = {
    permission: options.permission ?? 'default',
    requestPermission: vi.fn(async () => {
      notification.permission = options.answer ?? 'granted'
      return notification.permission
    }),
  }
  Object.defineProperty(navigator, 'serviceWorker', { value: serviceWorker, configurable: true })
  Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true })
  Object.defineProperty(window, 'Notification', { value: notification, configurable: true })
  Object.defineProperty(window, 'isSecureContext', { value: options.secure ?? true, configurable: true })
  if (options.userAgent) Object.defineProperty(navigator, 'userAgent', { value: options.userAgent, configurable: true })
  return { pushManager, serviceWorker, notification, subscription: () => subscription }
}

afterEach(() => {
  for (const key of ['serviceWorker', 'userAgent'] as const) Reflect.deleteProperty(navigator, key)
  for (const key of ['PushManager', 'Notification', 'isSecureContext'] as const) Reflect.deleteProperty(window, key)
})

describe('push notifications on this device', () => {
  it('turns notifications on and off for this browser', async () => {
    const user = userEvent.setup()
    const browser = fakeBrowser()
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText('Notifications are off on this device.')).toBeInTheDocument()
    expect(screen.getByText('No device yet')).toBeInTheDocument()

    const turnOn = screen.getByRole('button', { name: 'Turn on notifications' })
    await waitFor(() => expect(turnOn).toBeEnabled())
    await user.click(turnOn)
    expect(await screen.findByText('This device receives notifications.')).toBeInTheDocument()
    expect(browser.notification.requestPermission).toHaveBeenCalledOnce()
    expect(browser.serviceWorker.register).toHaveBeenCalledWith('/sw.js', { scope: '/' })
    // Subscribed with the server's key, as bytes.
    const key = browser.pushManager.subscribe.mock.calls[0]![0].applicationServerKey
    expect(key).toHaveLength(65)
    expect(btoa(String.fromCharCode(...key)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')).toBe(MOCK_VAPID_KEY)
    expect(db.state.pushDevices.find((d) => d.endpoint === ENDPOINT)).toMatchObject({ user_id: 1 })
    const devices = screen.getByRole('region', { name: 'Your devices' })
    expect(within(devices).getByText('This device')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Turn off' }))
    expect(await screen.findByText('Notifications are off on this device.')).toBeInTheDocument()
    expect(browser.subscription()).toBeNull()
    expect(db.state.pushDevices.some((d) => d.endpoint === ENDPOINT)).toBe(false)
  })

  it('says so when the permission is not given', async () => {
    const user = userEvent.setup()
    fakeBrowser({ answer: 'default' })
    renderApp('/settings?tab=notifications')
    const turnOn = await screen.findByRole('button', { name: 'Turn on notifications' })
    await waitFor(() => expect(turnOn).toBeEnabled())
    await user.click(turnOn)
    expect(await screen.findByText(/Notifications were not allowed/)).toBeInTheDocument()
    expect(db.state.pushDevices.some((d) => d.endpoint === ENDPOINT)).toBe(false)
  })

  it('explains a blocked permission', async () => {
    fakeBrowser({ permission: 'denied' })
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText(/Notifications are blocked for this site/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn on notifications' })).not.toBeInTheDocument()
  })

  it('explains a browser without web push', async () => {
    Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText(/This browser can’t receive web push notifications/)).toBeInTheDocument()
  })

  it('needs HTTPS', async () => {
    fakeBrowser({ secure: false })
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText(/served over HTTPS/)).toBeInTheDocument()
  })

  it('asks iPhone users to add the app to their home screen first', async () => {
    fakeBrowser({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1' })
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText(/Tap Share, then Add to Home Screen/)).toBeInTheDocument()
  })

  it('points admins to a web push channel when there is none, and lists everyone’s devices', async () => {
    fakeBrowser()
    renderApp('/settings?tab=notifications')
    expect(await screen.findByText(/No web push channel yet/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Add one in Notifications' })).toHaveAttribute('href', '/notifications')
    const all = await screen.findByRole('region', { name: 'Everyone’s devices' })
    expect(await within(all).findByText(/oncall@example\.com/)).toBeInTheDocument()
    await userEvent.setup().click(within(all).getByRole('button', { name: 'Remove Safari on iPhone' }))
    await waitFor(() => expect(db.state.pushDevices.some((d) => d.id === 802)).toBe(false))
  })

  it('lets a viewer manage their own devices only', async () => {
    db.state.role = 'viewer'
    const user = userEvent.setup()
    fakeBrowser()
    renderApp('/settings?tab=notifications')
    const turnOn = await screen.findByRole('button', { name: 'Turn on notifications' })
    expect(screen.queryByRole('region', { name: 'Everyone’s devices' })).not.toBeInTheDocument()
    expect(await screen.findByText(/ask an admin to add one/)).toBeInTheDocument()
    await waitFor(() => expect(turnOn).toBeEnabled())
    await user.click(turnOn)
    expect(await screen.findByText('This device receives notifications.')).toBeInTheDocument()
  })
})

describe('web push channel', () => {
  it('creates a channel for chosen people', async () => {
    const user = userEvent.setup()
    renderApp('/notifications')
    await user.click(await screen.findByRole('button', { name: 'Add Channel' }))
    const dialog = await screen.findByRole('dialog', { name: 'New channel' })
    await user.selectOptions(within(dialog).getByLabelText('Type'), 'webpush')
    await user.type(within(dialog).getByLabelText('Name'), 'Phones')
    await user.selectOptions(within(dialog).getByLabelText('Recipients'), 'chosen')
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(within(dialog).getByText('Choose at least one person.')).toBeInTheDocument()
    await user.click(await within(dialog).findByRole('checkbox', { name: 'oncall@example.com' }))
    await user.click(within(dialog).getByRole('checkbox', { name: 'dev-team@example.com' }))
    await user.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(db.state.channels.at(-1)).toMatchObject({ type: 'webpush', name: 'Phones', config: { users: '2,3' } })
    const row = (await screen.findByText('Phones')).closest('li')!
    expect(within(row).getByText('The devices of 2 people')).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: 'Send Test' }))
    expect(await screen.findByText('Test notification sent to Phones.')).toBeInTheDocument()
  })
})
