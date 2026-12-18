import { afterEach, describe, expect, it } from 'vitest'
import { base64UrlToBytes, pushSupport } from './webpush'

afterEach(() => {
  for (const key of ['serviceWorker', 'userAgent', 'standalone'] as const) Reflect.deleteProperty(navigator, key)
  for (const key of ['PushManager', 'Notification', 'isSecureContext'] as const) Reflect.deleteProperty(window, key)
})

function capable() {
  Object.defineProperty(navigator, 'serviceWorker', { value: {}, configurable: true })
  Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true })
  Object.defineProperty(window, 'Notification', { value: { permission: 'default' }, configurable: true })
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
}

describe('web push helpers', () => {
  it('decodes base64url keys, with or without padding', () => {
    expect(Array.from(base64UrlToBytes('-_8'))).toEqual([251, 255])
    expect(Array.from(base64UrlToBytes('-_8='))).toEqual([251, 255])
    expect(base64UrlToBytes('BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8')).toHaveLength(65)
  })

  it('tells what the browser can do', () => {
    expect(pushSupport()).toBe('insecure')
    capable()
    expect(pushSupport()).toBe('ok')
    Reflect.deleteProperty(window, 'PushManager')
    expect(pushSupport()).toBe('unsupported')
  })

  it('sends iPhone and iPad users to the home screen app first', () => {
    capable()
    Object.defineProperty(navigator, 'userAgent', { value: 'Mozilla/5.0 (iPad; CPU OS 17_4 like Mac OS X) Safari/604.1', configurable: true })
    expect(pushSupport()).toBe('ios-install')
    Object.defineProperty(navigator, 'standalone', { value: true, configurable: true })
    expect(pushSupport()).toBe('ok')
  })
})
