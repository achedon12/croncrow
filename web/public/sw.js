// Croncrow's service worker: makes the interface installable, starts it
// offline from cached static files, and shows web push notifications.
//
// It caches static files only: the hashed /assets/* (scripts, styles,
// fonts), the icons and the manifest. API answers, pings, badges, metrics
// and the install script are never cached nor even intercepted. The page
// itself (index.html) is fetched from the network first; the cached copy
// only serves when the network fails.
//
// The build writes its id into BUILD (vite.config.ts), so every release
// installs a new worker that drops the old caches.
'use strict'

const BUILD = '__CRONCROW_BUILD__'
const PREFIX = 'croncrow-'
const CACHE = PREFIX + BUILD
const SHELL = '/'
const PRECACHE = [
  SHELL,
  '/manifest.webmanifest',
  '/theme-init.js',
  '/favicon.svg',
  '/icons/icon-192.png',
  '/icons/badge-96.png',
]

// Never handled by the worker, whatever the request.
const NEVER = /^\/(api|ping|badge|ical)(\/|$)|^\/metrics$|^\/install\.sh$/
// Static files: hashed ones never change, the others are refreshed in the
// background.
const HASHED = /^\/assets\//
const STATIC = /^\/(icons\/[\w.-]+\.png|manifest\.webmanifest|theme-init\.js|favicon\.svg|favicon-32\.png|apple-touch-icon\.png|(logo|wordmark)(-dark)?\.svg)$/

// The pages a notification may open: a job, a host or the alerts.
const LINK = /^\/(jobs\/[0-9]{1,19}|hosts\/[0-9]{1,19}|alerts)$/

function safePath(value) {
  return typeof value === 'string' && LINK.test(value) ? value : '/alerts'
}

function cacheable(response) {
  return response && response.ok && response.type === 'basic'
}

self.addEventListener('install', (event) => {
  event.waitUntil(
    (async () => {
      const cache = await caches.open(CACHE)
      await cache.addAll(PRECACHE)
      // The scripts and styles the page loads first, so it starts offline.
      const page = await cache.match(SHELL)
      const html = page ? await page.text() : ''
      const assets = [...html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1])
      await cache.addAll([...new Set(assets)])
      await self.skipWaiting()
    })(),
  )
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      const names = await caches.keys()
      await Promise.all(names.filter((name) => name.startsWith(PREFIX) && name !== CACHE).map((name) => caches.delete(name)))
      await self.clients.claim()
    })(),
  )
})

async function networkFirst(request) {
  const cache = await caches.open(CACHE)
  try {
    const response = await fetch(request)
    const type = response.headers.get('Content-Type') || ''
    if (cacheable(response) && type.startsWith('text/html')) await cache.put(SHELL, response.clone())
    return response
  } catch (error) {
    const cached = await cache.match(SHELL)
    if (cached) return cached
    throw error
  }
}

async function cacheFirst(request) {
  const cache = await caches.open(CACHE)
  const cached = await cache.match(request)
  if (cached) return cached
  const response = await fetch(request)
  if (cacheable(response)) await cache.put(request, response.clone())
  return response
}

async function staleWhileRevalidate(event) {
  const cache = await caches.open(CACHE)
  const cached = await cache.match(event.request)
  const refresh = fetch(event.request).then(async (response) => {
    if (cacheable(response)) await cache.put(event.request, response.clone())
    return response
  })
  if (cached) {
    event.waitUntil(refresh.catch(() => undefined))
    return cached
  }
  return refresh
}

self.addEventListener('fetch', (event) => {
  const request = event.request
  if (request.method !== 'GET') return
  const url = new URL(request.url)
  if (url.origin !== self.location.origin || NEVER.test(url.pathname)) return
  if (request.mode === 'navigate') {
    event.respondWith(networkFirst(request))
  } else if (HASHED.test(url.pathname)) {
    event.respondWith(cacheFirst(request))
  } else if (STATIC.test(url.pathname)) {
    event.respondWith(staleWhileRevalidate(event))
  }
})

self.addEventListener('push', (event) => {
  let data = {}
  try {
    data = event.data ? event.data.json() : {}
  } catch {
    data = {}
  }
  const text = (value, max) => (typeof value === 'string' ? value.slice(0, max) : '')
  const tag = text(data.tag, 64)
  const options = {
    body: text(data.body, 300),
    icon: '/icons/icon-192.png',
    badge: '/icons/badge-96.png',
    data: { url: safePath(data.url) },
  }
  if (tag) {
    options.tag = tag
    options.renotify = true
  }
  event.waitUntil(self.registration.showNotification(text(data.title, 150) || 'Croncrow', options))
})

self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  const target = new URL(safePath(event.notification.data && event.notification.data.url), self.location.origin).href
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      const open = windows.find((client) => new URL(client.url).origin === self.location.origin)
      if (open) {
        const focused = await open.focus()
        try {
          if (focused.url !== target) await focused.navigate(target)
          return
        } catch {
          // Not controlled by this worker: open a new window instead.
        }
      }
      await self.clients.openWindow(target)
    })(),
  )
})

// The browser renewed the subscription: register the new one, for the
// account signed in in this browser.
self.addEventListener('pushsubscriptionchange', (event) => {
  event.waitUntil(
    (async () => {
      let subscription = event.newSubscription
      const key = event.oldSubscription && event.oldSubscription.options.applicationServerKey
      if (!subscription && key) {
        subscription = await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key })
      }
      if (!subscription) return
      const session = await fetch('/api/session', { credentials: 'same-origin' })
      if (!session.ok) return
      const { csrf_token: csrf } = await session.json()
      await fetch('/api/push/subscriptions', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf },
        body: JSON.stringify(subscription.toJSON()),
      })
    })().catch(() => undefined),
  )
})
