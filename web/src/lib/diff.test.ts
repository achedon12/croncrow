import { describe, expect, it } from 'vitest'
import { diffLines, diffText, foldUnchanged, sideBySide, splitLines, type DiffLine } from './diff'

/** The diff as "  same", "- removed", "+ added" lines, like a unified diff. */
const unified = (lines: DiffLine[]) => lines.map((l) => `${l.type === 'same' ? ' ' : l.type === 'added' ? '+' : '-'} ${l.text}`)

/** Rebuilds both texts from a diff: what any correct diff must allow. */
function rebuild(lines: DiffLine[]) {
  return {
    a: lines.filter((l) => l.type !== 'added').map((l) => l.text),
    b: lines.filter((l) => l.type !== 'removed').map((l) => l.text),
  }
}

describe('splitLines', () => {
  it('drops the empty line after a final newline and reads CRLF', () => {
    expect(splitLines('')).toEqual([])
    expect(splitLines('a\nb\n')).toEqual(['a', 'b'])
    expect(splitLines('a\r\nb')).toEqual(['a', 'b'])
    expect(splitLines('\n')).toEqual([''])
  })
})

describe('diffLines', () => {
  it('finds nothing between identical texts', () => {
    const diff = diffText('one\ntwo\n', 'one\ntwo\n')
    expect(diff).toMatchObject({ added: 0, removed: 0, approximate: false })
    expect(diff.lines.every((l) => l.type === 'same')).toBe(true)
  })

  it('handles empty texts on either side', () => {
    expect(diffText('', '')).toEqual({ lines: [], added: 0, removed: 0, approximate: false })
    expect(unified(diffText('', 'a\nb').lines)).toEqual(['+ a', '+ b'])
    expect(unified(diffText('a\nb', '').lines)).toEqual(['- a', '- b'])
  })

  it('marks a changed line as removed then added, keeping the context', () => {
    const diff = diffText('start\n12 390 URLs\nend\n', 'start\n12 418 URLs\nend\n')
    expect(unified(diff.lines)).toEqual(['  start', '- 12 390 URLs', '+ 12 418 URLs', '  end'])
    expect(diff).toMatchObject({ added: 1, removed: 1 })
  })

  it('finds a shortest edit script', () => {
    // The classic example from Myers' paper: ABCABBA → CBABAC takes 5 edits.
    const diff = diffLines([...'ABCABBA'], [...'CBABAC'])
    expect(diff.added + diff.removed).toBe(5)
    expect(rebuild(diff.lines)).toEqual({ a: [...'ABCABBA'], b: [...'CBABAC'] })
  })

  it('numbers the lines of both sides', () => {
    const diff = diffText('a\nb\nc', 'a\nx\nb\nc')
    expect(diff.lines).toEqual([
      { type: 'same', text: 'a', oldLine: 1, newLine: 1 },
      { type: 'added', text: 'x', newLine: 2 },
      { type: 'same', text: 'b', oldLine: 2, newLine: 3 },
      { type: 'same', text: 'c', oldLine: 3, newLine: 4 },
    ])
  })

  it('stays correct on random edits', () => {
    let seed = 7
    const random = () => (seed = (seed * 16807) % 2147483647) / 2147483647
    for (let round = 0; round < 50; round++) {
      const a = Array.from({ length: Math.floor(random() * 40) }, () => String(Math.floor(random() * 6)))
      const b = a.filter(() => random() > 0.2).flatMap((line) => (random() > 0.85 ? [line, String(Math.floor(random() * 6))] : [line]))
      const diff = diffLines(a, b)
      expect(rebuild(diff.lines)).toEqual({ a, b })
      expect(diff.added).toBe(diff.lines.filter((l) => l.type === 'added').length)
    }
  })

  it('falls back to one block when the texts differ too much, without losing a line', () => {
    const a = Array.from({ length: 300 }, (_, i) => `old ${i}`)
    const b = Array.from({ length: 300 }, (_, i) => `new ${i}`)
    const diff = diffLines(['head', ...a, 'tail'], ['head', ...b, 'tail'], { maxEdits: 100 })
    expect(diff.approximate).toBe(true)
    expect(diff).toMatchObject({ added: 300, removed: 300 })
    expect(diff.lines[0]).toMatchObject({ type: 'same', text: 'head' })
    expect(diff.lines[1]).toMatchObject({ type: 'removed', text: 'old 0' })
    expect(diff.lines[301]).toMatchObject({ type: 'added', text: 'new 0' })
    expect(diff.lines.at(-1)).toMatchObject({ type: 'same', text: 'tail', oldLine: 302, newLine: 302 })
  })

  it('skips the exact comparison above the line cap', () => {
    const diff = diffLines(['a', 'b', 'c'], ['c', 'b', 'a'], { maxLines: 4 })
    expect(diff.approximate).toBe(true)
    expect(rebuild(diff.lines)).toEqual({ a: ['a', 'b', 'c'], b: ['c', 'b', 'a'] })
  })

  it('compares large outputs quickly', () => {
    const a = Array.from({ length: 20_000 }, (_, i) => `line ${i}`)
    const b = a.map((line, i) => (i % 500 === 0 ? `${line} changed` : line))
    const started = performance.now()
    const diff = diffLines(a, b)
    expect(performance.now() - started).toBeLessThan(2000)
    expect(diff).toMatchObject({ added: 40, removed: 40, approximate: false })
  })
})

describe('foldUnchanged', () => {
  const lines = diffText(Array.from({ length: 20 }, (_, i) => `l${i}`).join('\n'), Array.from({ length: 20 }, (_, i) => (i === 10 ? 'changed' : `l${i}`)).join('\n')).lines

  it('keeps three lines of context around a change and folds the rest', () => {
    const blocks = foldUnchanged(lines)
    expect(blocks.map((b) => [b.kind, b.lines.length])).toEqual([
      ['unchanged', 7],
      ['lines', 8],
      ['unchanged', 6],
    ])
  })

  it('does not fold a short stretch', () => {
    const blocks = foldUnchanged(diffText('a\nb\nc\nd', 'a\nb\nc\nx').lines)
    expect(blocks).toHaveLength(1)
  })

  it('returns nothing for nothing', () => {
    expect(foldUnchanged([])).toEqual([])
  })
})

describe('sideBySide', () => {
  it('puts removed lines in front of the added ones replacing them', () => {
    const rows = sideBySide(diffText('a\nb\nc\nd', 'a\nB\nd\ne').lines)
    expect(rows.map((r) => [r.left?.text ?? null, r.right?.text ?? null])).toEqual([
      ['a', 'a'],
      ['b', 'B'],
      ['c', null],
      ['d', 'd'],
      [null, 'e'],
    ])
  })
})
