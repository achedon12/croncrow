/** The longest runbook, in bytes (docs/runbooks.md). */
export const RUNBOOK_MAX_BYTES = 64 * 1024

/** The size of a runbook as the server counts it: UTF-8 bytes, trimmed. */
export function runbookBytes(text: string): number {
  return new TextEncoder().encode(text.replace(/\r\n?/g, '\n').trim()).length
}
