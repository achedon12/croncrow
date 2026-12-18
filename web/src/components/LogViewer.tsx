import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { ChevronDown, ChevronUp, Search, TriangleAlert, WrapText } from 'lucide-react'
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
}

/** Terminal output with ANSI colours, search, line wrapping and copy. Always dark, like a terminal. */
export function LogViewer({ output, truncated, size }: LogViewerProps) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const searchId = useId()
  const [query, setQuery] = useState('')
  const [current, setCurrent] = useState(0)
  const [wrap, setWrap] = useState(true)
  const scroller = useRef<HTMLDivElement>(null)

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

  const gutter = String(lines.length).length

  return (
    <div className="overflow-hidden rounded-xl border border-line bg-[#111216] text-[#e6e6e3] dark:border-line">
      <div className="flex flex-wrap items-center gap-2 border-b border-white/10 px-2 py-2 sm:px-3">
        <div className="relative min-w-0 flex-1 basis-48">
          <label htmlFor={searchId} className="sr-only">
            {t('log.search')}
          </label>
          <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-[#a9abb0]" aria-hidden="true" />
          <input
            id={searchId}
            type="search"
            value={query}
            onChange={(event) => {
              setQuery(event.target.value)
              setCurrent(0)
            }}
            onKeyDown={onSearchKey}
            placeholder={t('log.searchPlaceholder')}
            autoComplete="off"
            spellCheck={false}
            className="h-10 w-full rounded-lg border border-white/15 bg-white/5 pl-8 pr-24 text-sm text-[#f6f4ef] placeholder:text-[#a9abb0] focus-visible:border-amber focus-visible:outline-none focus-visible:ring-3 focus-visible:ring-amber/30 sm:h-9"
          />
          {query ? (
            <span
              className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-xs text-[#a9abb0] tabular-nums"
              aria-live="polite"
            >
              {count ? t('log.matchPosition', { current: active + 1, count }) : t('log.noMatch')}
            </span>
          ) : null}
        </div>
        <div className="flex items-center gap-0.5">
          <IconButton
            label={t('log.prevMatch')}
            size="sm"
            onClick={() => step(-1)}
            disabled={!count}
            className="text-[#c9cacd] hover:bg-white/10 hover:text-white focus-visible:outline-amber"
          >
            <ChevronUp className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton
            label={t('log.nextMatch')}
            size="sm"
            onClick={() => step(1)}
            disabled={!count}
            className="text-[#c9cacd] hover:bg-white/10 hover:text-white focus-visible:outline-amber"
          >
            <ChevronDown className="size-4" aria-hidden="true" />
          </IconButton>
          <IconButton
            label={t('log.wrap')}
            size="sm"
            aria-pressed={wrap}
            onClick={() => setWrap((w) => !w)}
            className={cn(
              'hover:bg-white/10 hover:text-white focus-visible:outline-amber',
              wrap ? 'bg-white/10 text-amber' : 'text-[#c9cacd]',
            )}
          >
            <WrapText className="size-4" aria-hidden="true" />
          </IconButton>
          <CopyButton
            iconOnly
            text={() => stripAnsi(output)}
            label={t('log.copy')}
            className="text-[#c9cacd] hover:bg-white/10 hover:text-white focus-visible:outline-amber"
          />
        </div>
      </div>

      {truncated ? (
        <p className="flex items-start gap-2 border-b border-white/10 bg-amber/10 px-3 py-2 text-[0.8125rem] text-[#ffd58a]">
          <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          {t('log.truncated', { size: f.bytes(size) })}
        </p>
      ) : null}

      <div
        ref={scroller}
        role="region"
        aria-label={t('log.region')}
        // Focusable so the output can be scrolled with the keyboard.
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        tabIndex={0}
        className="relative max-h-[28rem] overflow-auto overscroll-contain py-2 font-mono text-[0.8125rem] leading-[1.6] focus-visible:outline-offset-[-2px] focus-visible:outline-amber sm:max-h-[34rem]"
      >
        <div className={cn(wrap ? 'min-w-0' : 'w-max min-w-full')}>
          {lines.map((line, index) => (
            <div key={index} className="flex hover:bg-white/[0.03]">
              <span
                aria-hidden="true"
                className="sticky left-0 shrink-0 select-none bg-[#111216] pl-3 pr-3 text-right text-[#6b6e75] tabular-nums"
                style={{ width: `${gutter + 2.5}ch` }}
              >
                {index + 1}
              </span>
              <span className={cn('min-w-0 flex-1 pr-4', wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre')}>
                {line.length === 0
                  ? '\n'
                  : line.map((piece, i) =>
                      piece.match !== undefined ? (
                        <mark
                          key={i}
                          data-match={piece.match}
                          className={cn(
                            'rounded-[2px]',
                            piece.match === active ? 'bg-amber text-ink' : cn(piece.className, 'bg-amber/30 text-[inherit]'),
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
      <p className="sr-only" aria-live="polite">
        {query && count ? tn('log.matches', count) : ''}
      </p>
    </div>
  )
}
