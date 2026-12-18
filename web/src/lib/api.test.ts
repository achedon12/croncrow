import { afterEach, describe, expect, it, vi } from 'vitest'
import { http, HttpResponse } from 'msw'
import { server } from '../test/server'
import { api, ApiError, NetworkError, getCsrfToken, onUnauthorized, request, setCsrfToken } from './api'

afterEach(() => {
  setCsrfToken(null)
  onUnauthorized(null)
})

describe('api client', () => {
  it('fetches the CSRF token before the first state-changing request and sends it', async () => {
    let seen: string | null = null
    server.use(
      http.get('/api/session', () => HttpResponse.json({ email: 'a@b.c', csrf_token: 'tok-1' })),
      http.delete('/api/channels/:id', ({ request: req }) => {
        seen = req.headers.get('X-CSRF-Token')
        return new HttpResponse(null, { status: 204 })
      }),
    )
    await api.deleteChannel(1)
    expect(seen).toBe('tok-1')
    expect(getCsrfToken()).toBe('tok-1')
  })

  it('sends no CSRF token on GET, and signs in without asking for one', async () => {
    setCsrfToken('tok-2')
    let getHeader: string | null = 'unset'
    let sessionCalls = 0
    server.use(
      http.get('/api/settings', ({ request: req }) => {
        getHeader = req.headers.get('X-CSRF-Token')
        return HttpResponse.json({ retention_days: 30, default_grace_minutes: 5, public_url: '' })
      }),
      http.get('/api/session', () => {
        sessionCalls++
        return HttpResponse.json({ error: 'no' }, { status: 401 })
      }),
      http.post('/api/login', () => new HttpResponse(null, { status: 204 })),
    )
    await api.settings()
    expect(getHeader).toBeNull()
    setCsrfToken(null)
    await api.login('a@b.c', 'secret-pass')
    expect(sessionCalls).toBe(0)
  })

  it('turns {"error"} answers into ApiError with the status', async () => {
    server.use(http.get('/api/jobs/:id', () => HttpResponse.json({ error: 'job not found' }, { status: 404 })))
    const error = await api.job(99).catch((e: unknown) => e)
    expect(error).toBeInstanceOf(ApiError)
    expect(error).toMatchObject({ status: 404, message: 'job not found' })
  })

  it('falls back to the status text when the body is not JSON', async () => {
    server.use(http.get('/api/overview', () => new HttpResponse('boom', { status: 502, statusText: 'Bad Gateway' })))
    await expect(api.overview()).rejects.toMatchObject({ status: 502, message: 'Bad Gateway' })
  })

  it('reports network failures as NetworkError', async () => {
    server.use(http.get('/api/hosts', () => HttpResponse.error()))
    await expect(api.hosts()).rejects.toBeInstanceOf(NetworkError)
  })

  it('calls the unauthorized handler on a 401 from a regular endpoint', async () => {
    const handler = vi.fn()
    onUnauthorized(handler)
    setCsrfToken('stale')
    server.use(http.get('/api/hosts', () => HttpResponse.json({ error: 'not signed in' }, { status: 401 })))
    await expect(api.hosts()).rejects.toMatchObject({ status: 401 })
    expect(handler).toHaveBeenCalledOnce()
    expect(getCsrfToken()).toBeNull()
  })

  it('does not treat a 401 from login or session as an expired session', async () => {
    const handler = vi.fn()
    onUnauthorized(handler)
    server.use(
      http.post('/api/login', () => HttpResponse.json({ error: 'invalid' }, { status: 401 })),
      http.get('/api/session', () => HttpResponse.json({ error: 'no' }, { status: 401 })),
    )
    await expect(api.login('a@b.c', 'nope-nope-nope')).rejects.toMatchObject({ status: 401 })
    await expect(api.session()).rejects.toMatchObject({ status: 401 })
    expect(handler).not.toHaveBeenCalled()
  })

  it('builds query strings without empty values', async () => {
    let url = ''
    server.use(
      http.get('/api/jobs', ({ request: req }) => {
        url = req.url
        return HttpResponse.json({ items: [], total: 0 })
      }),
    )
    await api.jobs({ page: 2, status: 'failing', q: '' }, 25)
    expect(new URL(url).search).toBe('?status=failing&page=2&per_page=25')
  })

  it('returns undefined for 204 answers', async () => {
    server.use(http.post('/api/logout', () => new HttpResponse(null, { status: 204 })))
    setCsrfToken('x')
    await expect(request('POST', '/api/logout')).resolves.toBeUndefined()
  })
})
