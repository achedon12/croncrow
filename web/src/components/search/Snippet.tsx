import { snippetParts } from '../../lib/snippet'
import { cn } from '../../lib/cn'

/** A search snippet with its matched words highlighted; text only, never HTML. */
export function Snippet({ text, className }: { text: string; className?: string }) {
  return (
    <p className={cn('wrap-break-word font-mono text-xs leading-relaxed text-fg-2', className)} translate="no">
      {snippetParts(text).map((part, index) =>
        part.mark ? (
          <mark key={index} className="rounded-sm bg-accent-soft px-0.5 font-semibold text-fg">
            {part.text}
          </mark>
        ) : (
          <span key={index}>{part.text}</span>
        ),
      )}
    </p>
  )
}
