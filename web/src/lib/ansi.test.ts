import { describe, expect, it } from 'vitest'
import { highlightSegments, normalizeOutput, parseAnsi, stripAnsi, xterm256 } from './ansi'

const RED = '\u001b[31m'
const BOLD_GREEN = '\u001b[1;32m'
const RESET = '\u001b[0m'

describe('parseAnsi', () => {
  it('turns colour codes into classes and keeps the text', () => {
    const segments = parseAnsi(`ok ${RED}ERROR${RESET} done`)
    expect(segments.map((s) => s.text).join('')).toBe('ok ERROR done')
    expect(segments.find((s) => s.text === 'ERROR')?.className).toBe('ansi-red-fg')
  })

  it('maps decorations to utility classes', () => {
    const [segment] = parseAnsi(`${BOLD_GREEN}✔${RESET}`)
    expect(segment?.className).toContain('ansi-green-fg')
    expect(segment?.className).toContain('font-bold')
  })

  it('renders 256-colour and true-colour codes as inline colours', () => {
    expect(parseAnsi('\u001b[38;5;208mx')[0]?.style?.color).toBe(xterm256(208))
    expect(parseAnsi('\u001b[38;2;10;20;30mx')[0]?.style?.color).toBe('rgb(10, 20, 30)')
  })

  it('never produces HTML from the output', () => {
    const segments = parseAnsi('<img src=x onerror=alert(1)>')
    expect(segments).toEqual([{ text: '<img src=x onerror=alert(1)>' }])
  })
})

describe('normalizeOutput', () => {
  it('keeps only the last state of a line rewritten with carriage returns', () => {
    expect(normalizeOutput('progress 10%\rprogress 100%\nnext\r\n')).toBe('progress 100%\nnext\n')
  })
})

describe('stripAnsi', () => {
  it('returns the plain text', () => {
    expect(stripAnsi(`${RED}a${RESET}b`)).toBe('ab')
  })
})

describe('xterm256', () => {
  it('covers the cube and the grey ramp', () => {
    expect(xterm256(16)).toBe('rgb(0, 0, 0)')
    expect(xterm256(231)).toBe('rgb(255, 255, 255)')
    expect(xterm256(232)).toBe('rgb(8, 8, 8)')
  })
})

describe('highlightSegments', () => {
  it('finds every case-insensitive match, even across colours', () => {
    const segments = parseAnsi(`Err${RED}or${RESET} and error`)
    const { pieces, count } = highlightSegments(segments, 'ERROR')
    expect(count).toBe(2)
    const first = pieces.filter((p) => p.match === 0)
    expect(first.map((p) => p.text)).toEqual(['Err', 'or'])
    expect(first[1]?.className).toBe('ansi-red-fg')
    expect(pieces.filter((p) => p.match === 1).map((p) => p.text)).toEqual(['error'])
    expect(pieces.map((p) => p.text).join('')).toBe('Error and error')
  })

  it('returns the segments untouched without a query or a match', () => {
    const segments = parseAnsi('hello')
    expect(highlightSegments(segments, '')).toEqual({ pieces: segments, count: 0 })
    expect(highlightSegments(segments, 'zzz').count).toBe(0)
  })
})
