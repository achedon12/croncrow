/** A piece of a search snippet: plain text, or a matched word. */
export interface SnippetPart {
  text: string
  mark: boolean
}

const OPEN = '\u0002'
const CLOSE = '\u0003'

/**
 * Splits a snippet whose matched words sit between U+0002 and U+0003. The
 * result is text only, rendered as React children: nothing is parsed as HTML.
 * Stray or unbalanced markers are dropped.
 */
export function snippetParts(snippet: string): SnippetPart[] {
  const parts: SnippetPart[] = []
  let mark = false
  let buffer = ''
  const flush = () => {
    if (buffer) {
      const last = parts.at(-1)
      if (last && last.mark === mark) last.text += buffer
      else parts.push({ text: buffer, mark })
    }
    buffer = ''
  }
  for (const char of snippet) {
    if (char === OPEN) {
      flush()
      mark = true
    } else if (char === CLOSE) {
      flush()
      mark = false
    } else buffer += char
  }
  flush()
  return parts
}
