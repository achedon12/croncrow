import { useEffect, useRef, useState } from 'react'
import { api } from './api'
import type { LiveEnd } from './types'

/**
 * connecting: the stream is opening; live: connected; reconnecting: the
 * connection dropped and the browser is opening it again; ended: the run
 * finished; unavailable: the server refused the stream (gone, too many
 * streams, an older server).
 */
export type LiveState = 'connecting' | 'live' | 'reconnecting' | 'ended' | 'unavailable'

export interface LiveOutput {
  state: LiveState
  /** What arrived so far, skipped parts marked with `marker`. */
  text: string
  /** The live buffer reached the server's output limit. */
  truncated: boolean
  end: LiveEnd | null
}

/** Manual reconnections after the browser gave up (it retries by itself while it can). */
const MAX_RETRIES = 5

function parse<T>(data: string): T | null {
  try {
    return JSON.parse(data) as T
  } catch {
    return null
  }
}

/**
 * Follows a running run's output with Server-Sent Events. The browser resumes
 * after the last event it got (Last-Event-ID) when the connection drops, so
 * nothing arrives twice. `marker` turns skipped bytes into a line of text.
 * Mount it with a key per run: the state starts fresh for each one.
 */
export function useLiveOutput(runId: number | null, marker: (bytes: number) => string, onEnd?: (end: LiveEnd) => void): LiveOutput {
  const [live, setLive] = useState<LiveOutput>({ state: 'connecting', text: '', truncated: false, end: null })
  const markerRef = useRef(marker)
  const onEndRef = useRef(onEnd)
  useEffect(() => {
    markerRef.current = marker
    onEndRef.current = onEnd
  })

  useEffect(() => {
    if (runId === null || typeof EventSource === 'undefined') return
    let source: EventSource | null = null
    let retries = 0
    let timer: number | undefined
    let done = false

    const open = (fresh: boolean) => {
      // A new EventSource starts over from the beginning of the run's output.
      if (!fresh) setLive((prev) => ({ ...prev, state: 'reconnecting', text: '', truncated: false }))
      const es = new EventSource(api.runLiveUrl(runId))
      source = es
      es.onopen = () => {
        retries = 0
        setLive((prev) => ({ ...prev, state: 'live' }))
      }
      es.addEventListener('output', (event) => {
        const data = parse<{ text?: string }>((event as MessageEvent<string>).data)
        if (typeof data?.text === 'string') {
          const text = data.text
          setLive((prev) => ({ ...prev, state: 'live', text: prev.text + text }))
        }
      })
      es.addEventListener('skipped', (event) => {
        const data = parse<{ bytes?: number }>((event as MessageEvent<string>).data)
        if (typeof data?.bytes === 'number' && data.bytes > 0) {
          const line = markerRef.current(data.bytes)
          setLive((prev) => ({ ...prev, text: `${prev.text}${prev.text && !prev.text.endsWith('\n') ? '\n' : ''}${line}\n` }))
        }
      })
      es.addEventListener('truncated', () => setLive((prev) => ({ ...prev, truncated: true })))
      es.addEventListener('end', (event) => {
        done = true
        es.close()
        const end = parse<LiveEnd>((event as MessageEvent<string>).data)
        setLive((prev) => ({ ...prev, state: 'ended', end }))
        if (end) onEndRef.current?.(end)
      })
      es.onerror = () => {
        if (done) return
        if (es.readyState === EventSource.CONNECTING) {
          setLive((prev) => ({ ...prev, state: 'reconnecting' }))
          return
        }
        // Closed: the server refused the stream, or the browser gave up.
        es.close()
        if (retries >= MAX_RETRIES) {
          setLive((prev) => ({ ...prev, state: 'unavailable' }))
          return
        }
        retries++
        setLive((prev) => ({ ...prev, state: 'reconnecting' }))
        timer = window.setTimeout(() => open(false), Math.min(30_000, 1000 * 2 ** retries))
      }
    }
    open(true)
    return () => {
      done = true
      window.clearTimeout(timer)
      source?.close()
    }
  }, [runId])

  return live
}
