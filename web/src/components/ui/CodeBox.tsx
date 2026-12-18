import { CopyButton } from './CopyButton'

/** A block of code or a command, with a copy button in its corner. */
export function CodeBox({ text, testId, prompt = true, label }: { text: string; testId?: string; prompt?: boolean; label?: string }) {
  return (
    <div className="relative overflow-hidden rounded-lg border border-code-border bg-code">
      <pre
        className="scroll-code overflow-x-auto px-3.5 py-3 pr-12 font-mono text-[0.8125rem] leading-relaxed whitespace-pre-wrap break-all text-code-fg"
        translate="no"
        data-testid={testId}
        aria-label={label}
      >
        {prompt ? <span className="select-none text-code-muted">$ </span> : null}
        {text}
      </pre>
      <div className="absolute top-2 right-2">
        <CopyButton text={text} iconOnly size="xs" variant="ghost" className="text-code-muted hover:bg-white/10 hover:text-code-fg" />
      </div>
    </div>
  )
}
