// The builder of the cron helper: a field of a 5-field expression as a
// simple control (every, every N, at, between, list) and back.

export type PartMode = 'every' | 'step' | 'at' | 'between' | 'list' | 'custom'

export interface FieldPart {
  mode: PartMode
  /** The step, the value, or the start of a range. */
  a: string
  /** The end of a range. */
  b: string
  /** The list, or the field as written when no simple control fits it. */
  text: string
}

/** The calendar macros and the fields they stand for (internal/cronexpr). */
export const CRON_MACROS: Record<string, string> = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *',
}

const WORD = '[A-Za-z0-9]+'

/** Reads one field into the control that writes it back unchanged. */
export function readField(text: string): FieldPart {
  const part = { a: '', b: '', text }
  if (text === '*') return { ...part, mode: 'every' }
  let m = /^\*\/(\d+)$/.exec(text)
  if (m) return { ...part, mode: 'step', a: m[1]! }
  if (new RegExp(`^${WORD}$`).test(text)) return { ...part, mode: 'at', a: text }
  m = new RegExp(`^(${WORD})-(${WORD})$`).exec(text)
  if (m) return { ...part, mode: 'between', a: m[1]!, b: m[2]! }
  if (new RegExp(`^${WORD}(,${WORD})+$`).test(text)) return { ...part, mode: 'list' }
  return { ...part, mode: 'custom' }
}

/** Writes a field from its control. Empty inputs stay empty: the server then says what is missing. */
export function writeField(part: FieldPart): string {
  switch (part.mode) {
    case 'every':
      return '*'
    case 'step':
      return `*/${part.a.trim()}`
    case 'at':
      return part.a.trim()
    case 'between':
      return `${part.a.trim()}-${part.b.trim()}`
    default:
      return part.text.replace(/\s+/g, '')
  }
}

/** The five fields of an expression the builder can edit (a macro gives its own), else null. */
export function builderFields(expression: string): string[] | null {
  const expr = expression.trim()
  const macro = CRON_MACROS[expr.toLowerCase()]
  const fields = (macro ?? expr).split(/\s+/)
  return fields.length === 5 && fields.every(Boolean) ? fields : null
}

/** The part a mode starts from when the user switches to it, keeping what fits. */
export function switchMode(part: FieldPart, mode: PartMode, first: number): FieldPart {
  const a = part.a || String(first)
  switch (mode) {
    case 'step':
      return { ...part, mode, a: /^\d+$/.test(part.a) && part.mode === 'step' ? part.a : '2' }
    case 'between':
      return { ...part, mode, a, b: part.b || a }
    case 'list':
      return { ...part, mode, text: part.mode === 'at' ? part.a : part.mode === 'list' ? part.text : a }
    case 'custom':
      return { ...part, mode, text: writeField(part) }
    default:
      return { ...part, mode, a }
  }
}
