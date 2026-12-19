// A line diff for comparing two run outputs: Myers' algorithm on lines, with a
// cap on the work so a huge or completely different pair never blocks the page.

export type DiffType = 'same' | 'added' | 'removed'

export interface DiffLine {
  type: DiffType
  text: string
  /** 1-based line number in the first text (same and removed lines). */
  oldLine?: number
  /** 1-based line number in the second text (same and added lines). */
  newLine?: number
}

export interface LineDiff {
  lines: DiffLine[]
  added: number
  removed: number
  /**
   * True when the texts differ too much to compare within the limits: the
   * common start and end are kept, everything between is one removed block
   * followed by one added block.
   */
  approximate: boolean
}

export interface DiffOptions {
  /** Most edits (added plus removed lines) the exact comparison looks for. */
  maxEdits?: number
  /** Most lines, both texts together, compared exactly once the common start and end are set aside. */
  maxLines?: number
}

const DEFAULTS: Required<DiffOptions> = { maxEdits: 2000, maxLines: 40_000 }

/** Lines of a text, without the empty one after a final newline. */
export function splitLines(text: string): string[] {
  if (text === '') return []
  const lines = text.split(/\r?\n/)
  if (lines.at(-1) === '') lines.pop()
  return lines
}

type Edit = 0 | 1 | 2 // same, removed, added

/**
 * Myers' O((N+M)·D) shortest edit script on integer ids. Returns the edits from
 * start to end, or null when more than `maxEdits` are needed.
 */
function myers(a: Int32Array, b: Int32Array, maxEdits: number): Edit[] | null {
  const n = a.length
  const m = b.length
  const max = Math.min(n + m, maxEdits)
  const offset = max + 1
  const v = new Int32Array(2 * max + 3)
  // Each step only keeps the diagonals it can reach, so memory grows with D², not D·(N+M).
  const trace: Int32Array[] = []
  let found = false
  for (let d = 0; d <= max && !found; d++) {
    trace.push(v.slice(offset - d - 1, offset + d + 2))
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[offset + k - 1]! < v[offset + k + 1]!) ? v[offset + k + 1]! : v[offset + k - 1]! + 1
      let y = x - k
      while (x < n && y < m && a[x] === b[y]) {
        x++
        y++
      }
      v[offset + k] = x
      if (x >= n && y >= m) {
        found = true
        break
      }
    }
  }
  if (!found) return null

  const edits: Edit[] = []
  let x = n
  let y = m
  for (let d = trace.length - 1; d >= 0; d--) {
    const row = trace[d]!
    const at = (k: number) => row[k + d + 1]!
    const k = x - y
    const prevK = k === -d || (k !== d && at(k - 1) < at(k + 1)) ? k + 1 : k - 1
    const prevX = at(prevK)
    const prevY = prevX - prevK
    while (x > prevX && y > prevY) {
      edits.push(0)
      x--
      y--
    }
    if (d > 0) edits.push(x === prevX ? 2 : 1)
    x = prevX
    y = prevY
  }
  return edits.reverse()
}

/** Compares two lists of lines. */
export function diffLines(a: string[], b: string[], options: DiffOptions = {}): LineDiff {
  const { maxEdits, maxLines } = { ...DEFAULTS, ...options }

  // The common start and end cost nothing to set aside, and usually are most of a log.
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--
    endB--
  }

  // Lines become integers so the inner loop compares numbers.
  const ids = new Map<string, number>()
  const toIds = (lines: string[], from: number, to: number) => {
    const out = new Int32Array(to - from)
    for (let i = from; i < to; i++) {
      const line = lines[i]!
      let id = ids.get(line)
      if (id === undefined) {
        id = ids.size
        ids.set(line, id)
      }
      out[i - from] = id
    }
    return out
  }

  const middleA = endA - start
  const middleB = endB - start
  let edits: Edit[] | null = null
  if (middleA + middleB <= maxLines) edits = myers(toIds(a, start, endA), toIds(b, start, endB), maxEdits)
  const approximate = edits === null
  if (!edits) edits = [...Array<Edit>(middleA).fill(1), ...Array<Edit>(middleB).fill(2)]

  const lines: DiffLine[] = []
  let added = 0
  let removed = 0
  for (let i = 0; i < start; i++) lines.push({ type: 'same', text: a[i]!, oldLine: i + 1, newLine: i + 1 })
  let i = start
  let j = start
  for (const edit of edits) {
    if (edit === 0) {
      lines.push({ type: 'same', text: a[i]!, oldLine: i + 1, newLine: j + 1 })
      i++
      j++
    } else if (edit === 1) {
      lines.push({ type: 'removed', text: a[i]!, oldLine: i + 1 })
      removed++
      i++
    } else {
      lines.push({ type: 'added', text: b[j]!, newLine: j + 1 })
      added++
      j++
    }
  }
  for (; i < a.length; i++, j++) lines.push({ type: 'same', text: a[i]!, oldLine: i + 1, newLine: j + 1 })
  return { lines, added, removed, approximate }
}

/** Compares two texts line by line. */
export function diffText(a: string, b: string, options?: DiffOptions): LineDiff {
  return diffLines(splitLines(a), splitLines(b), options)
}

export type DiffBlock = { kind: 'lines'; lines: DiffLine[] } | { kind: 'unchanged'; lines: DiffLine[] }

/**
 * Groups the lines for display: changes with a few lines of context around
 * them, and the long unchanged stretches between them folded.
 */
export function foldUnchanged(lines: DiffLine[], context = 3): DiffBlock[] {
  const blocks: DiffBlock[] = []
  let i = 0
  while (i < lines.length) {
    if (lines[i]!.type !== 'same') {
      let end = i
      while (end < lines.length && lines[end]!.type !== 'same') end++
      pushLines(blocks, lines.slice(i, end))
      i = end
      continue
    }
    let end = i
    while (end < lines.length && lines[end]!.type === 'same') end++
    const run = lines.slice(i, end)
    const before = i === 0 ? 0 : context
    const after = end === lines.length ? 0 : context
    // Folding fewer than a handful of lines hides nothing useful.
    if (run.length - before - after <= 2) pushLines(blocks, run)
    else {
      if (before) pushLines(blocks, run.slice(0, before))
      blocks.push({ kind: 'unchanged', lines: run.slice(before, run.length - after) })
      if (after) pushLines(blocks, run.slice(run.length - after))
    }
    i = end
  }
  return blocks
}

function pushLines(blocks: DiffBlock[], lines: DiffLine[]) {
  const last = blocks.at(-1)
  if (last?.kind === 'lines') last.lines.push(...lines)
  else blocks.push({ kind: 'lines', lines: [...lines] })
}

export interface SideBySideRow {
  left?: DiffLine
  right?: DiffLine
}

/** Pairs lines for two columns: unchanged lines face each other, removed lines face the added ones that replace them. */
export function sideBySide(lines: DiffLine[]): SideBySideRow[] {
  const rows: SideBySideRow[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]!
    if (line.type === 'same') {
      rows.push({ left: line, right: line })
      i++
      continue
    }
    const removed: DiffLine[] = []
    const added: DiffLine[] = []
    while (i < lines.length && lines[i]!.type !== 'same') {
      const change = lines[i]!
      ;(change.type === 'removed' ? removed : added).push(change)
      i++
    }
    for (let r = 0; r < Math.max(removed.length, added.length); r++) rows.push({ left: removed[r], right: added[r] })
  }
  return rows
}
