import Anser from 'anser'
import type { CSSProperties } from 'react'

export interface AnsiSegment {
  text: string
  className?: string
  style?: CSSProperties
}

export interface AnsiPiece extends AnsiSegment {
  /** Index of the search match this piece belongs to, if any. */
  match?: number
}

const STANDARD = [
  [0, 0, 0],
  [205, 49, 49],
  [13, 188, 121],
  [229, 229, 16],
  [36, 114, 200],
  [188, 63, 188],
  [17, 168, 205],
  [229, 229, 229],
  [102, 102, 102],
  [241, 76, 76],
  [35, 209, 139],
  [245, 245, 67],
  [59, 142, 234],
  [214, 112, 214],
  [41, 184, 219],
  [255, 255, 255],
]

/** RGB of an xterm 256-colour palette entry. */
export function xterm256(index: number): string {
  if (index < 16) {
    const [r, g, b] = STANDARD[index] ?? [255, 255, 255]
    return `rgb(${r}, ${g}, ${b})`
  }
  if (index < 232) {
    const n = index - 16
    const level = (v: number) => (v === 0 ? 0 : 55 + v * 40)
    return `rgb(${level(Math.floor(n / 36))}, ${level(Math.floor(n / 6) % 6)}, ${level(n % 6)})`
  }
  const grey = 8 + (index - 232) * 10
  return `rgb(${grey}, ${grey}, ${grey})`
}

function colour(name: string | null, truecolor: string | null, kind: 'fg' | 'bg'): { className?: string; css?: string } {
  if (!name) return {}
  if (name === 'ansi-truecolor' && truecolor) return { css: `rgb(${truecolor})` }
  const palette = /^ansi-palette-(\d+)$/.exec(name)
  if (palette) return { css: xterm256(Number(palette[1])) }
  return { className: `${name}-${kind}` }
}

const DECORATION_CLASSES: Record<string, string> = {
  bold: 'font-bold',
  dim: 'opacity-70',
  italic: 'italic',
  underline: 'underline',
  strikethrough: 'line-through',
  hidden: 'invisible',
}

/**
 * Applies what a terminal would do with carriage returns: a progress bar that
 * rewrites its line only keeps its last state. CRLF line endings are kept as LF.
 */
export function normalizeOutput(raw: string): string {
  return raw
    .split('\n')
    .map((line) => {
      const trimmed = line.endsWith('\r') ? line.slice(0, -1) : line
      const cr = trimmed.lastIndexOf('\r')
      return cr === -1 ? trimmed : trimmed.slice(cr + 1)
    })
    .join('\n')
}

/** Splits terminal output into styled segments. Text is never turned into HTML. */
export function parseAnsi(raw: string): AnsiSegment[] {
  const entries = Anser.ansiToJson(normalizeOutput(raw), { use_classes: true, remove_empty: true })
  const segments: AnsiSegment[] = []
  for (const entry of entries) {
    if (!entry.content) continue
    const fg = colour(entry.fg, entry.fg_truecolor, 'fg')
    const bg = colour(entry.bg, entry.bg_truecolor, 'bg')
    const classes = [fg.className, bg.className, ...entry.decorations.map((d) => DECORATION_CLASSES[d])].filter(
      (c): c is string => Boolean(c),
    )
    const style: CSSProperties = {}
    if (fg.css) style.color = fg.css
    if (bg.css) style.backgroundColor = bg.css
    const segment: AnsiSegment = { text: entry.content }
    if (classes.length) segment.className = classes.join(' ')
    if (fg.css || bg.css) segment.style = style
    segments.push(segment)
  }
  return segments
}

/** The output without escape sequences, as it would be copied from a terminal. */
export function stripAnsi(raw: string): string {
  return parseAnsi(raw)
    .map((s) => s.text)
    .join('')
}

/**
 * Cuts segments at every case-insensitive occurrence of `query`, so matches can be
 * highlighted even when they span several colours.
 */
export function highlightSegments(segments: AnsiSegment[], query: string): { pieces: AnsiPiece[]; count: number } {
  const needle = query.toLocaleLowerCase()
  if (!needle) return { pieces: segments, count: 0 }

  const haystack = segments
    .map((s) => s.text)
    .join('')
    .toLocaleLowerCase()
  const ranges: [number, number][] = []
  for (let from = haystack.indexOf(needle); from !== -1; from = haystack.indexOf(needle, from + needle.length)) {
    ranges.push([from, from + needle.length])
  }
  if (!ranges.length) return { pieces: segments, count: 0 }

  const pieces: AnsiPiece[] = []
  let offset = 0
  let r = 0
  for (const segment of segments) {
    const start = offset
    const end = offset + segment.text.length
    let cursor = start
    while (cursor < end) {
      while (r < ranges.length && ranges[r]![1] <= cursor) r++
      const range = ranges[r]
      if (!range || range[0] >= end) {
        pieces.push({ ...segment, text: segment.text.slice(cursor - start) })
        cursor = end
      } else if (range[0] > cursor) {
        pieces.push({ ...segment, text: segment.text.slice(cursor - start, range[0] - start) })
        cursor = range[0]
      } else {
        const stop = Math.min(range[1], end)
        pieces.push({ ...segment, text: segment.text.slice(cursor - start, stop - start), match: r })
        cursor = stop
      }
    }
    offset = end
  }
  return { pieces, count: ranges.length }
}
