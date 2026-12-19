// A small Markdown parser for runbooks: headings, paragraphs, emphasis,
// inline code, fenced and indented code blocks, lists (nested), block
// quotes, rules, links and simple tables. It returns a tree that the
// Markdown component renders as React elements: there is no HTML in it, so
// raw HTML in the text stays text. Links keep only http:, https:, mailto:
// and paths of this site. Every step runs in about linear time (no regular
// expression that backtracks over the input), and nesting is bounded.

export type Align = 'left' | 'center' | 'right' | null

export type Inline =
  | { type: 'text'; value: string }
  | { type: 'code'; value: string }
  | { type: 'em' | 'strong'; children: Inline[] }
  | { type: 'link'; href: string; external: boolean; children: Inline[] }
  | { type: 'br' }

export type Block =
  | { type: 'heading'; level: number; children: Inline[] }
  | { type: 'paragraph'; children: Inline[] }
  | { type: 'code'; lang: string; value: string }
  | { type: 'quote'; children: Block[] }
  | { type: 'list'; ordered: boolean; start: number; tight: boolean; items: Block[][] }
  | { type: 'rule' }
  | { type: 'table'; align: Align[]; head: Inline[][]; rows: Inline[][][] }

/** How deep block quotes and lists nest; deeper, the text is a paragraph. */
export const MAX_BLOCK_DEPTH = 12
/** How deep emphasis nests; deeper, it is left out (the text stays). */
export const MAX_INLINE_DEPTH = 16
/** The most columns of a table. */
const MAX_COLUMNS = 32

// --- links --------------------------------------------------------------------

/**
 * The address a link may point to, or null: http:, https: and mailto: URLs,
 * and paths of this site ("/jobs/3"). Anything with a control character or
 * a space, another scheme (javascript:, data:, vbscript:...), a
 * protocol-relative address ("//host") or a backslash is refused.
 */
export function safeHref(raw: string): string | null {
  const href = raw.trim()
  if (!href || href.length > 2048) return null
  for (let i = 0; i < href.length; i++) {
    const code = href.charCodeAt(i)
    if (code <= 0x20 || code === 0x7f || (code >= 0x80 && code <= 0x9f) || href[i] === '\\') return null
  }
  const lower = href.toLowerCase()
  let base: string
  if (href.startsWith('/')) {
    if (href.startsWith('//')) return null
    base = 'https://croncrow.invalid'
  } else if (lower.startsWith('http://') || lower.startsWith('https://') || lower.startsWith('mailto:')) {
    base = ''
  } else {
    return null
  }
  try {
    const url = base ? new URL(href, base) : new URL(href)
    if (base && url.origin !== base) return null
    if (!['http:', 'https:', 'mailto:'].includes(url.protocol)) return null
    if (url.protocol !== 'mailto:' && !url.hostname) return null
  } catch {
    return null
  }
  return href
}

function linkNode(href: string, children: Inline[]): Inline {
  return { type: 'link', href, external: !href.startsWith('/'), children }
}

// --- inline -------------------------------------------------------------------

const ASCII_PUNCT = '!"#$%&\'()*+,-./:;<=>?@[\\]^_`{|}~'

function isSpace(ch: string | undefined): boolean {
  return ch === undefined || ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r' || ch === '\f' || ch === '\v' || ch === '\u00a0'
}

const PUNCT = /\p{P}|\p{S}/u
function isPunct(ch: string | undefined): boolean {
  return ch !== undefined && (ASCII_PUNCT.includes(ch) || PUNCT.test(ch))
}

interface Match {
  id: number
  strong: boolean
}

type Token =
  | { k: 'text'; v: string }
  | { k: 'node'; node: Inline }
  | { k: 'delim'; ch: string; n: number; orig: number; open: boolean; close: boolean; opens: Match[]; closes: number[] }

/** Positions of the runs of backticks, by length, for code spans. */
function backtickRuns(s: string): Map<number, number[]> {
  const runs = new Map<number, number[]>()
  for (let i = 0; i < s.length; ) {
    if (s[i] !== '`') {
      const next = s.indexOf('`', i)
      if (next === -1) break
      i = next
      continue
    }
    let j = i
    while (s[j] === '`') j++
    const list = runs.get(j - i) ?? []
    list.push(i)
    runs.set(j - i, list)
    i = j
  }
  return runs
}

/** The first number of a sorted list greater than after, or -1. */
function firstAfter(list: number[], after: number): number {
  let lo = 0
  let hi = list.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (list[mid]! > after) hi = mid
    else lo = mid + 1
  }
  return lo < list.length ? list[lo]! : -1
}

/** For each "[", the index of its matching "]" (-1 for none). */
function bracketPairs(s: string): Map<number, number> {
  const pairs = new Map<number, number>()
  const open: number[] = []
  for (let i = 0; i < s.length; i++) {
    const ch = s[i]
    if (ch === '\\') {
      i++
    } else if (ch === '[') {
      open.push(i)
    } else if (ch === ']' && open.length) {
      pairs.set(open.pop()!, i)
    }
  }
  return pairs
}

/** For each index, the next ")" at or after it (-1 for none). */
function nextParens(s: string): Int32Array {
  const out = new Int32Array(s.length + 1)
  let next = -1
  out[s.length] = -1
  for (let i = s.length - 1; i >= 0; i--) {
    if (s[i] === ')') next = i
    out[i] = next
  }
  return out
}

/** The destination of a link, "(url)" or "(url "title")", or null. */
function destination(inner: string): string | null {
  let rest = inner.trim()
  let url: string
  if (rest.startsWith('<')) {
    const end = rest.indexOf('>')
    if (end === -1) return null
    url = rest.slice(1, end)
    rest = rest.slice(end + 1).trim()
  } else {
    let end = 0
    while (end < rest.length && !isSpace(rest[end])) end++
    url = rest.slice(0, end)
    rest = rest.slice(end).trim()
  }
  if (rest && !(rest.length >= 2 && (rest[0] === '"' || rest[0] === "'") && rest[rest.length - 1] === rest[0])) return null
  return url
}

const MAX_DESTINATION = 2200

const SPECIAL = new Set(['\\', '`', '*', '_', '[', '!', '<', 'h', '\n'])

/** Parses inline Markdown. Links are not parsed inside a link's text. */
export function parseInline(s: string, links = true): Inline[] {
  const tokens: Token[] = []
  let buf = ''
  const flush = () => {
    if (buf) tokens.push({ k: 'text', v: buf })
    buf = ''
  }
  const push = (node: Inline) => {
    flush()
    tokens.push({ k: 'node', node })
  }
  let ticks: Map<number, number[]> | null = null
  let brackets: Map<number, number> | null = null
  let parens: Int32Array | null = null
  const n = s.length
  let i = 0
  while (i < n) {
    const ch = s[i]!
    if (!SPECIAL.has(ch)) {
      let j = i + 1
      while (j < n && !SPECIAL.has(s[j]!)) j++
      buf += s.slice(i, j)
      i = j
      continue
    }
    if (ch === '\\') {
      const next = s[i + 1]
      if (next === '\n') {
        push({ type: 'br' })
        i += 2
      } else if (next !== undefined && ASCII_PUNCT.includes(next)) {
        buf += next
        i += 2
      } else {
        buf += ch
        i++
      }
      continue
    }
    if (ch === '\n') {
      // Two spaces or more before the end of a line: a line break.
      const hard = buf.endsWith('  ')
      let end = buf.length
      while (end > 0 && (buf[end - 1] === ' ' || buf[end - 1] === '\t')) end--
      buf = buf.slice(0, end)
      if (hard) push({ type: 'br' })
      else buf += '\n'
      i++
      while (s[i] === ' ' || s[i] === '\t') i++
      continue
    }
    if (ch === '`') {
      let j = i
      while (s[j] === '`') j++
      const len = j - i
      ticks ??= backtickRuns(s)
      const close = firstAfter(ticks.get(len) ?? [], i)
      if (close === -1) {
        buf += s.slice(i, j)
        i = j
        continue
      }
      let code = s.slice(j, close).replace(/\n/g, ' ')
      if (code.length > 2 && code.startsWith(' ') && code.endsWith(' ') && code.trim()) code = code.slice(1, -1)
      push({ type: 'code', value: code })
      i = close + len
      continue
    }
    if (ch === '*' || ch === '_') {
      let j = i
      while (s[j] === ch) j++
      const before = i === 0 ? undefined : s[i - 1]
      const after = s[j]
      const left = !isSpace(after) && (!isPunct(after) || isSpace(before) || isPunct(before))
      const right = !isSpace(before) && (!isPunct(before) || isSpace(after) || isPunct(after))
      const open = ch === '*' ? left : left && (!right || isPunct(before))
      const close = ch === '*' ? right : right && (!left || isPunct(after))
      flush()
      tokens.push({ k: 'delim', ch, n: j - i, orig: j - i, open, close, opens: [], closes: [] })
      i = j
      continue
    }
    if (links && (ch === '[' || (ch === '!' && s[i + 1] === '['))) {
      const at = ch === '!' ? i + 1 : i
      brackets ??= bracketPairs(s)
      const end = brackets.get(at)
      if (end !== undefined && s[end + 1] === '(') {
        parens ??= nextParens(s)
        const closeParen = parens[end + 2] ?? -1
        // A destination is short: longer, it is not one (and the search
        // stays linear).
        const url = closeParen === -1 || closeParen - end > MAX_DESTINATION ? null : destination(s.slice(end + 2, closeParen))
        if (url !== null) {
          const label = parseInline(s.slice(at + 1, end), false)
          const href = safeHref(url)
          if (href) {
            // An image is shown as a link to it: no picture is loaded.
            push(linkNode(href, label.length ? label : [{ type: 'text', value: href }]))
          } else {
            flush()
            for (const node of label) tokens.push({ k: 'node', node })
          }
          i = closeParen + 1
          continue
        }
      }
      buf += ch
      i++
      continue
    }
    if (links && ch === '<') {
      let j = i + 1
      while (j < n && s[j] !== '>' && s[j] !== '<' && !isSpace(s[j])) j++
      if (s[j] === '>') {
        const inner = s.slice(i + 1, j)
        const href = safeHref(inner.includes(':') || !inner.includes('@') ? inner : `mailto:${inner}`)
        if (href && (inner.includes(':') || inner.includes('@'))) {
          push(linkNode(href, [{ type: 'text', value: inner }]))
          i = j + 1
          continue
        }
      }
      buf += ch
      i++
      continue
    }
    if (links && ch === 'h' && (i === 0 || isSpace(s[i - 1]) || s[i - 1] === '(') && (s.startsWith('https://', i) || s.startsWith('http://', i))) {
      let j = i
      while (j < n && !isSpace(s[j]) && s[j] !== '<') j++
      // Trailing punctuation ends the sentence, not the address.
      while (j > i && '.,:;!?*_\'"'.includes(s[j - 1]!)) j--
      if (s[j - 1] === ')') {
        const url = s.slice(i, j)
        if (url.split('(').length < url.split(')').length) j--
      }
      const url = s.slice(i, j)
      const href = safeHref(url)
      if (href) {
        push(linkNode(href, [{ type: 'text', value: url }]))
        i = j
        continue
      }
    }
    buf += ch
    i++
  }
  flush()
  matchEmphasis(tokens)
  return buildInline(tokens)
}

/** Pairs the runs of * and _, as CommonMark's delimiter algorithm does. */
function matchEmphasis(tokens: Token[]) {
  const stack: number[] = []
  // Below these, an opener for such a closer was looked for already.
  const bottoms = new Map<string, number>()
  let ids = 0
  for (let index = 0; index < tokens.length; index++) {
    const t = tokens[index]!
    if (t.k !== 'delim') continue
    while (t.close && t.n > 0) {
      const key = `${t.ch}${t.open ? 1 : 0}${t.orig % 3}`
      const bottom = bottoms.get(key) ?? 0
      let found = -1
      for (let at = stack.length - 1; at >= bottom; at--) {
        const o = tokens[stack[at]!]!
        if (o.k !== 'delim' || o.ch !== t.ch || !o.open || o.n === 0) continue
        if ((o.close || t.open) && (o.orig + t.orig) % 3 === 0 && !(o.orig % 3 === 0 && t.orig % 3 === 0)) continue
        found = at
        break
      }
      if (found === -1) {
        bottoms.set(key, stack.length)
        break
      }
      const o = tokens[stack[found]!]! as Extract<Token, { k: 'delim' }>
      const strong = o.n >= 2 && t.n >= 2
      const id = ids++
      o.opens.push({ id, strong })
      t.closes.push(id)
      o.n -= strong ? 2 : 1
      t.n -= strong ? 2 : 1
      // The runs between them are text now.
      stack.length = o.n > 0 ? found + 1 : found
      for (const [k, v] of bottoms) if (v > stack.length) bottoms.set(k, stack.length)
    }
    if (t.open && t.n > 0) stack.push(index)
  }
}

interface Frame {
  id: number
  strong: boolean
  flat: boolean
  children: Inline[]
}

function addText(list: Inline[], value: string) {
  if (!value) return
  const last = list[list.length - 1]
  if (last?.type === 'text') last.value += value
  else list.push({ type: 'text', value })
}

function buildInline(tokens: Token[]): Inline[] {
  const root: Inline[] = []
  const frames: Frame[] = []
  const current = () => (frames.length ? frames[frames.length - 1]!.children : root)
  const add = (node: Inline) => {
    if (node.type === 'text') addText(current(), node.value)
    else current().push(node)
  }
  for (const t of tokens) {
    if (t.k === 'text') {
      addText(current(), t.v)
      continue
    }
    if (t.k === 'node') {
      add(t.node)
      continue
    }
    for (const id of t.closes) {
      const top = frames[frames.length - 1]
      if (!top || top.id !== id) continue
      frames.pop()
      if (top.flat) top.children.forEach(add)
      else current().push({ type: top.strong ? 'strong' : 'em', children: top.children })
    }
    addText(current(), t.ch.repeat(t.n))
    for (let k = t.opens.length - 1; k >= 0; k--) {
      const o = t.opens[k]!
      frames.push({ id: o.id, strong: o.strong, flat: frames.length >= MAX_INLINE_DEPTH, children: [] })
    }
  }
  // Every opener has its closer; this only guards against a mistake.
  while (frames.length) frames.pop()!.children.forEach((node) => root.push(node))
  return root
}

// --- blocks -------------------------------------------------------------------

function indentOf(line: string): number {
  let i = 0
  while (line[i] === ' ') i++
  return i
}

function isBlank(line: string): boolean {
  return line.trim() === ''
}

/** A run of 3 or more -, * or _ (spaces between allowed). */
function isRule(t: string): boolean {
  const ch = t[0]
  if (ch !== '-' && ch !== '*' && ch !== '_') return false
  let count = 0
  for (const c of t) {
    if (c === ch) count++
    else if (c !== ' ' && c !== '\t') return false
  }
  return count >= 3
}

interface Fence {
  ch: string
  len: number
  info: string
}

function fenceOf(t: string): Fence | null {
  const ch = t[0]
  if (ch !== '`' && ch !== '~') return null
  let len = 0
  while (t[len] === ch) len++
  if (len < 3) return null
  const info = t.slice(len).trim()
  if (ch === '`' && info.includes('`')) return null
  return { ch, len, info }
}

interface Marker {
  ordered: boolean
  start: number
  /** The bullet or the delimiter ("." or ")"). */
  kind: string
  /** Where the item's text starts. */
  width: number
  empty: boolean
}

function markerOf(line: string): Marker | null {
  const indent = indentOf(line)
  if (indent > 3) return null
  let i = indent
  let ordered = false
  let start = 1
  let kind: string
  const ch = line[i]
  if (ch === '-' || ch === '*' || ch === '+') {
    kind = ch
    i++
  } else {
    let j = i
    while (j < line.length && j - i < 9 && line[j]! >= '0' && line[j]! <= '9') j++
    if (j === i || (line[j] !== '.' && line[j] !== ')')) return null
    ordered = true
    start = Number(line.slice(i, j))
    kind = line[j]!
    i = j + 1
  }
  if (i < line.length && line[i] !== ' ' && line[i] !== '\t') return null
  const rest = line.slice(i)
  if (!rest.trim()) return { ordered, start, kind, width: i + 1, empty: true }
  const spaces = indentOf(rest)
  return { ordered, start, kind, width: i + (spaces > 4 ? 1 : spaces), empty: false }
}

/** Splits a row of a table into its cells (a "\|" stays in its cell). */
function cells(line: string): string[] {
  let t = line.trim()
  if (t.startsWith('|')) t = t.slice(1)
  if (t.endsWith('|') && !t.endsWith('\\|')) t = t.slice(0, -1)
  const out: string[] = []
  let cell = ''
  for (let i = 0; i < t.length; i++) {
    if (t[i] === '\\' && t[i + 1] === '|') {
      cell += '|'
      i++
    } else if (t[i] === '|') {
      out.push(cell.trim())
      cell = ''
    } else {
      cell += t[i]
    }
  }
  out.push(cell.trim())
  return out
}

function alignments(line: string): Align[] | null {
  if (!line.includes('-') || !line.includes('|')) return null
  const out: Align[] = []
  for (const c of cells(line)) {
    if (!c) return null
    const left = c.startsWith(':')
    const right = c.endsWith(':')
    const dashes = c.slice(left ? 1 : 0, right ? -1 : undefined)
    if (!dashes || [...dashes].some((d) => d !== '-')) return null
    out.push(left && right ? 'center' : right ? 'right' : left ? 'left' : null)
  }
  return out.length <= MAX_COLUMNS ? out : null
}

/** Whether a line starts a block other than a paragraph. */
function startsBlock(line: string): boolean {
  if (indentOf(line) > 3) return false
  const t = line.trimStart()
  if (fenceOf(t) || isRule(t) || t.startsWith('>')) return true
  if (t.startsWith('#')) {
    let k = 0
    while (t[k] === '#') k++
    if (k <= 6 && (k === t.length || t[k] === ' ' || t[k] === '\t')) return true
  }
  const m = markerOf(line)
  return m !== null && !m.empty && (!m.ordered || m.start === 1)
}

function heading(t: string): Block | null {
  let k = 0
  while (t[k] === '#') k++
  if (k === 0 || k > 6 || (k < t.length && t[k] !== ' ' && t[k] !== '\t')) return null
  let text = t.slice(k).trim()
  let j = text.length
  while (j > 0 && text[j - 1] === '#') j--
  if (j === 0) text = ''
  else if (j < text.length && (text[j - 1] === ' ' || text[j - 1] === '\t')) text = text.slice(0, j).trimEnd()
  return { type: 'heading', level: k, children: parseInline(text) }
}

function paragraph(lines: string[]): Block {
  return { type: 'paragraph', children: parseInline(lines.map((l) => l.trimStart()).join('\n').trimEnd()) }
}

function parseBlocks(lines: string[], depth: number): Block[] {
  const out: Block[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]!
    if (isBlank(line)) {
      i++
      continue
    }
    const indent = indentOf(line)
    if (indent >= 4) {
      const code: string[] = []
      while (i < lines.length && (isBlank(lines[i]!) || indentOf(lines[i]!) >= 4)) code.push(lines[i++]!.slice(4))
      while (code.length && isBlank(code[code.length - 1]!)) code.pop()
      out.push({ type: 'code', lang: '', value: code.join('\n') })
      continue
    }
    const t = line.slice(indent)
    const fence = fenceOf(t)
    if (fence) {
      const code: string[] = []
      i++
      while (i < lines.length) {
        const l = lines[i]!
        const close = indentOf(l) <= 3 ? fenceOf(l.trimStart()) : null
        if (close && close.ch === fence.ch && close.len >= fence.len && !close.info) break
        let strip = 0
        while (strip < indent && l[strip] === ' ') strip++
        code.push(l.slice(strip))
        i++
      }
      i++
      out.push({ type: 'code', lang: fence.info.split(/\s/)[0] ?? '', value: code.join('\n') })
      continue
    }
    const h = t.startsWith('#') ? heading(t) : null
    if (h) {
      out.push(h)
      i++
      continue
    }
    if (isRule(t)) {
      out.push({ type: 'rule' })
      i++
      continue
    }
    if (t.startsWith('>')) {
      const inner: string[] = []
      while (i < lines.length && indentOf(lines[i]!) <= 3 && lines[i]!.trimStart().startsWith('>')) {
        const l = lines[i]!.trimStart().slice(1)
        inner.push(l.startsWith(' ') ? l.slice(1) : l)
        i++
      }
      out.push(depth >= MAX_BLOCK_DEPTH ? paragraph(inner) : { type: 'quote', children: parseBlocks(inner, depth + 1) })
      continue
    }
    const marker = markerOf(line)
    if (marker) {
      i = parseList(lines, i, marker, depth, out)
      continue
    }
    if (line.includes('|') && i + 1 < lines.length) {
      const align = alignments(lines[i + 1]!)
      const head = cells(line)
      if (align && head.length === align.length) {
        const rows: Inline[][][] = []
        i += 2
        while (i < lines.length && !isBlank(lines[i]!) && lines[i]!.includes('|') && !startsBlock(lines[i]!)) {
          const row = cells(lines[i]!).slice(0, align.length)
          while (row.length < align.length) row.push('')
          rows.push(row.map((c) => parseInline(c)))
          i++
        }
        out.push({ type: 'table', align, head: head.map((c) => parseInline(c)), rows })
        continue
      }
    }
    const para: string[] = [line]
    i++
    while (i < lines.length && !isBlank(lines[i]!) && !startsBlock(lines[i]!)) para.push(lines[i++]!)
    out.push(paragraph(para))
  }
  return out
}

/** Reads a list from line i; returns the line after it. */
function parseList(lines: string[], i: number, first: Marker, depth: number, out: Block[]): number {
  const items: Block[][] = []
  let loose = false
  let marker: Marker | null = first
  while (marker) {
    const width = marker.width
    const item: string[] = [marker.empty ? '' : lines[i]!.slice(width)]
    i++
    let blankBefore = false
    let next: Marker | null = null
    while (i < lines.length) {
      const l = lines[i]!
      if (isBlank(l)) {
        item.push('')
        blankBefore = true
        i++
        continue
      }
      if (indentOf(l) >= width) {
        if (blankBefore && item.some((x) => x !== '')) loose = true
        item.push(l.slice(width))
        blankBefore = false
        i++
        continue
      }
      const m = markerOf(l)
      if (m && m.ordered === first.ordered && m.kind === first.kind) {
        if (blankBefore) loose = true
        next = m
        break
      }
      if (!blankBefore && !startsBlock(l) && !m) {
        // A lazy line: the item's paragraph goes on.
        item.push(l.trimStart())
        i++
        continue
      }
      break
    }
    while (item.length && isBlank(item[item.length - 1]!)) item.pop()
    items.push(depth >= MAX_BLOCK_DEPTH ? [paragraph(item)] : parseBlocks(item, depth + 1))
    marker = next
  }
  out.push({ type: 'list', ordered: first.ordered, start: first.start, tight: !loose, items })
  return i
}

/** Parses a Markdown text into blocks. */
export function parseMarkdown(source: string): Block[] {
  const lines = source
    .replace(/\r\n?/g, '\n')
    .split('\u0000')
    .join('\ufffd')
    .split('\n')
    .map((line) => {
      // Tabs at the start of a line count as 4 spaces.
      let j = 0
      while (line[j] === '\t' || line[j] === ' ') j++
      return j && line.slice(0, j).includes('\t') ? line.slice(0, j).replace(/\t/g, '    ') + line.slice(j) : line
    })
  return parseBlocks(lines, 0)
}
