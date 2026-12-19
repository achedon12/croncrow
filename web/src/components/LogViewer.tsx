import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { ChevronDown, ChevronUp, Download, Maximize2, Minimize2, Search, TriangleAlert, WrapText } from 'lucide-react'
import { highlightSegments, parseAnsi, stripAnsi, type AnsiPiece } from '../lib/ansi'
import { cn } from '../lib/cn'
import { useFormat } from '../lib/useFormat'
import { useI18n } from '../i18n/useI18n'
import { CopyButton } from './ui/CopyButton'
import { IconButton } from './ui/Button'

/** Groups pieces into lines, cutting pieces that contain newlines. */
function toLines(pieces: AnsiPiece[]): AnsiPiece[][] {
  const lines: AnsiPiece[][] = [[]]
  for (const piece of pieces) {
    const parts = piece.text.split('\n')
    parts.forEach((text, index) => {
      if (index > 0) lines.push([])
      if (text) lines[lines.length - 1]!.push({ ...piece, text })
    })
  }
  if (lines.length > 1 && lines[lines.length - 1]!.length === 0) lines.pop()
  return lines
}

interface LogViewerProps {
  output: string
  truncated: boolean
  size: number
  /** Shown in the toolbar, e.g. the run's start time. */
  title?: ReactNode
  /** Name of the downloaded file, without extension. */
  fileName?: string
  /**
   * Live output: keeps the end in view while true; scrolling up by hand
   * calls onFollowChange(false).
   */
  follow?: boolean
  onFollowChange?: (follow: boolean) => void
  /** A line to show and highlight (from 1), e.g. a match of the output search. */
  line?: number
}

const toolButton = 'text-code-muted hover:bg-white/10 hover:text-code-fg focus-visible:outline-code-mark disabled:opacity-40'

/**
 * Terminal output with ANSI colours, line numbers, search with highlights,
 * wrapping, copy, download and full screen. Dark in every theme, like a terminal.
 */
export function LogViewer({ output, truncated, size, title, fileName = 'output', follow, onFollowChange, line }: LogViewerProps) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const searchId = useId()
  const [query, setQuery] = useState('')
  const [current, setCurrent] = useState(0)
  const [wrap, setWrap] = useState(true)
  const [fullscreen, setFullscreen] = useState(false)
  const scroller = useRef<HTMLDivElement>(null)
  const root = useRef<HTMLDivElement>(null)

  const segments = useMemo(() => parseAnsi(output), [output])
  const { pieces, count } = useMemo(() => highlightSegments(segments, query), [segments, query])
  const lines = useMemo(() => toLines(pieces), [pieces])
  const active = count ? Math.min(current, count - 1) : 0

  useEffect(() => {
    const box = scroller.current
    const mark = box?.querySelector<HTMLElement>(`[data-match="${active}"]`)
    if (!box || !mark) return
    const top = mark.offsetTop - box.clientHeight / 2
    const left = mark.offsetLeft - box.clientWidth / 3
    box.scrollTo({ top: Math.max(0, top), left: Math.max(0, left) })
  }, [active, count, query])

  // The line asked for is brought into view once the output is there.
  useEffect(() => {
    const box = scroller.current
    const row = line ? box?.querySelector<HTMLElement>(`[data-line="${line}"]`) : null
    if (!box || !row) return
    box.scrollTo({ top: Math.max(0, row.offsetTop - box.clientHeight / 3) })
  }, [line, lines.length])

  // Following: the newest lines stay in view.
  useEffect(() => {
    const box = scroller.current
    if (follow && box) box.scrollTop = box.scrollHeight
  }, [follow, output])

  const onScroll = () => {
    const box = scroller.current
    if (!follow || !box || !onFollowChange) return
    if (box.scrollHeight - box.scrollTop - box.clientHeight > 24) onFollowChange(false)
  }

  // Full screen: Escape leaves it, and the page behind doesn't scroll.
  useEffect(() => {
    if (!fullscreen) return
    const previous = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) setFullscreen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => {
      document.body.style.overflow = previous
      window.removeEventListener('keydown', onKey)
    }
  }, [fullscreen])

  const step = (delta: number) => {
    if (!count) return
    setCurrent((active + delta + count) % count)
  }

  const onSearchKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter') {
      event.preventDefault()
      step(event.shiftKey ? -1 : 1)
    } else if (event.key === 'Escape' && query) {
      event.preventDefault()
      setQuery('')
    }
  }

  const download = () => {
    const blob = new Blob([stripAnsi(output)], { type: 'text/plain;charset=utf-8' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `${fileName.replace(/[^\w.-]+/g, '-')}.txt`
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  const gutter = String(lines.length).length

  return (
    <div
      ref={root}
      className={cn(
        'flex flex-col overflow-hidden border border-code-border bg-code text-code-fg',
        fullscreen ? 'fixed inset-0 z-[70] rounded-none pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]' : 'rounded-xl',
      )}
    >
      <div className="flex flex-wrap items-center gap-2 border-b border-code-border bg-code-bar px-2 py-1.5 sm:flex-nowrap sm:px-3">
        <div className="flex min-w-0 flex-1 items-center gap-2 pl-1 sm:max-w-[40%] sm:flex-none">
          <span aria-hidden="true" className="hidden gap-1.5 sm:flex">
            <span className="size-2.5 rounded-full bg-white/15" />
            <span className="size-2.5 rounded-full bg-white/15" />
            <span className="size-2.5 rounded-full bg-white/15" />
          </span>
          {title ? <span className="truncate font-mono text-xs text-code-muted">{title}</span> : null}
        </div>
        <div className="relative order-last min-w-0 flex-1 basis-full sm:order-none sm:ml-auto sm:max-w-72 sm:basis-auto">
          <label htmlFor={searchId} className="sr-only">
            {t('log.search')}
          </label>
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-code-muted" aria-hidden="true" />
          <input
            id={searchId}
            type="search"
            data-shortcut-search=""
            value={query}
            onChange={(event) => {
              setQuery(event.target.value)
              setCurrent(0)
            }}
            onKeyDown={onSearchKey}
            placeholder={t('log.searchPlaceholder')}
            autoComplete="off"
            spellCheck={false}
            className="h-9 w-full rounded-md border border-code-border bg-code pl-8 pr-20 text-base text-code-fg placeholder:text-code-muted focus-visible:border-code-mark focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-code-mark/30 sm:h-8 sm:text-13"
          />
          {query ? (
            <span className="tabular pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-code-muted" aria-live="polite">
              {count ? t('log.matchPosition', { current: active + 1, count }) : t('log.noMatch')}
            </span>
          ) : null}
        </div>
        <div className="ml-auto flex items-center gap-0.5 sm:ml-0">
          <IconButton label={t('log.prevMatch')} size="sm" onClick={() => step(-1)} disabled={!count} className={toolButton}>
            <ChevronUp className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton label={t('log.nextMatch')} size="sm" onClick={() => step(1)} disabled={!count} className={toolButton}>
            <ChevronDown className="size-4" aria-hidden="true" />
          </IconButton>
          <span aria-hidden="true" className="mx-1 h-5 w-px bg-code-border" />
          <IconButton
            label={t('log.wrap')}
            size="sm"
            aria-pressed={wrap}
            onClick={() => setWrap((w) => !w)}
            className={cn(toolButton, wrap && 'bg-white/10 text-code-fg')}
          >
            <WrapText className="size-4" aria-hidden="true" />
          </IconButton>
          <CopyButton iconOnly text={() => stripAnsi(output)} label={t('log.copy')} className={toolButton} />
          <IconButton label={t('log.download')} size="sm" onClick={download} className={toolButton}>
            <Download className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton
            label={fullscreen ? t('log.exitFullscreen') : t('log.fullscreen')}
            size="sm"
            onClick={() => setFullscreen((value) => !value)}
            className={toolButton}
          >
            {fullscreen ? <Minimize2 className="size-4" aria-hidden="true" /> : <Maximize2 className="size-4" aria-hidden="true" />}
          </IconButton>
        </div>
      </div>

      {truncated ? (
        <p className="flex items-start gap-2 border-b border-code-border bg-[#f5a524]/10 px-3 py-2 text-xs text-[#ffd58a]">
          <TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden="true" />
          {t('log.truncated', { size: f.bytes(size) })}
        </p>
      ) : null}

      <div
        ref={scroller}
        onScroll={onScroll}
        role="region"
        aria-label={t('log.region')}
        // Focusable so the output can be scrolled with the keyboard.
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        tabIndex={0}
        className={cn(
          'scroll-code relative overflow-auto overscroll-contain py-2 font-mono text-[0.8125rem] leading-[1.65] focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-code-mark',
          fullscreen ? 'min-h-0 flex-1' : 'max-h-[28rem] sm:max-h-[36rem]',
        )}
      >
        <div className={cn(wrap ? 'min-w-0' : 'w-max min-w-full')}>
          {lines.map((lineParts, index) => (
            <div
              key={index}
              data-line={index + 1}
              aria-current={line === index + 1 ? 'location' : undefined}
              className={cn('flex', line === index + 1 ? 'bg-code-mark/20 shadow-[inset_2px_0_0] shadow-code-mark' : 'hover:bg-white/[0.035]')}
            >
              <span
                aria-hidden="true"
                className="tabular sticky left-0 shrink-0 select-none bg-code pr-4 pl-3 text-right text-code-gutter"
                style={{ width: `${gutter + 3}ch` }}
              >
                {index + 1}
              </span>
              <span className={cn('min-w-0 flex-1 pr-4', wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre')}>
                {lineParts.length === 0
                  ? '\n'
                  : lineParts.map((piece, i) =>
                      piece.match !== undefined ? (
                        <mark
                          key={i}
                          data-match={piece.match}
                          className={cn(
                            'rounded-[2px]',
                            piece.match === active ? 'bg-code-mark text-code-mark-fg' : cn(piece.className, 'bg-code-mark/30 text-[inherit]'),
                          )}
                          style={piece.match === active ? undefined : piece.style}
                        >
                          {piece.text}
                        </mark>
                      ) : (
                        <span key={i} className={piece.className} style={piece.style}>
                          {piece.text}
                        </span>
                      ),
                    )}
              </span>
            </div>
          ))}
        </div>
      </div>
      <div className="tabular flex items-center justify-between gap-3 border-t border-code-border bg-code-bar px-3 py-1.5 text-[0.6875rem] text-code-muted">
        <span>{tn('log.lines', lines.length)}</span>
        <span>{f.bytes(size)}</span>
      </div>
      <p className="sr-only" aria-live="polite">
        {query && count ? tn('log.matches', count) : ''}
      </p>
    </div>
  )
}
