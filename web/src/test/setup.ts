import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { afterEach, beforeAll, afterAll } from 'vitest'
import { server, resetMockServer } from './server'
import { LOCALES } from '../i18n/context'
import { loadLocale } from '../i18n/messages'

beforeAll(async () => {
  server.listen({ onUnhandledFrame: 'error' })
  // Languages load on demand in the app; tests have them all at hand.
  await Promise.all(LOCALES.map((locale) => loadLocale(locale)))
})
afterEach(async () => {
  cleanup()
  // Let requests still in flight from the unmounted app settle against the old data.
  await new Promise((resolve) => setTimeout(resolve, 30))
  resetMockServer()
  localStorage.clear()
})
afterAll(() => server.close())

// jsdom lacks these.
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList
}
if (!HTMLDialogElement.prototype.showModal) {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
    this.removeAttribute('open')
  }
}
Element.prototype.scrollIntoView ??= function scrollIntoView() {}
Element.prototype.scrollTo ??= function scrollTo() {}
window.scrollTo = () => {}
