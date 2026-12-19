import { useMemo, type ReactNode } from 'react'
import { cn } from '../../lib/cn'
import { parseMarkdown, type Block, type Inline } from '../../lib/markdown'

const HEADING = ['h1', 'h2', 'h3', 'h4', 'h5', 'h6'] as const
const HEADING_CLASS = ['text-lg', 'text-base', 'text-sm', 'text-sm', 'text-13', 'text-13']

function inline(nodes: Inline[]): ReactNode[] {
  return nodes.map((node, i) => {
    switch (node.type) {
      case 'text':
        return node.value
      case 'code':
        return (
          <code key={i} className="rounded bg-surface-2 px-1 py-0.5 font-mono text-[0.8125em] text-fg" translate="no">
            {node.value}
          </code>
        )
      case 'em':
        return <em key={i}>{inline(node.children)}</em>
      case 'strong':
        return (
          <strong key={i} className="font-semibold text-fg">
            {inline(node.children)}
          </strong>
        )
      case 'link':
        return (
          <a
            key={i}
            href={node.href}
            className="font-medium text-accent-text underline underline-offset-2 hover:no-underline"
            {...(node.external ? { target: '_blank', rel: 'noopener noreferrer' } : {})}
          >
            {inline(node.children)}
          </a>
        )
      case 'br':
        return <br key={i} />
    }
  })
}

function blocks(list: Block[], offset: number, tight = false): ReactNode[] {
  return list.map((block, i) => {
    switch (block.type) {
      case 'heading': {
        const level = Math.min(block.level + offset, 6) - 1
        const Tag = HEADING[level]!
        return (
          <Tag key={i} className={cn('mt-5 mb-2 font-semibold text-fg first:mt-0', HEADING_CLASS[block.level - 1])}>
            {inline(block.children)}
          </Tag>
        )
      }
      case 'paragraph':
        return tight ? (
          <span key={i} className="block">
            {inline(block.children)}
          </span>
        ) : (
          <p key={i} className="my-2.5 first:mt-0 last:mb-0">
            {inline(block.children)}
          </p>
        )
      case 'code':
        return (
          <pre
            key={i}
            className="scroll-code my-3 overflow-x-auto rounded-lg border border-code-border bg-code px-3.5 py-3 font-mono text-[0.8125rem] leading-relaxed text-code-fg first:mt-0 last:mb-0"
            translate="no"
            data-lang={block.lang || undefined}
          >
            <code>{block.value}</code>
          </pre>
        )
      case 'quote':
        return (
          <blockquote key={i} className="my-3 border-l-2 border-border-strong pl-3.5 text-fg-2 first:mt-0 last:mb-0">
            {blocks(block.children, offset)}
          </blockquote>
        )
      case 'list': {
        const items = block.items.map((item, k) => (
          <li key={k} className="pl-1">
            {blocks(item, offset, block.tight)}
          </li>
        ))
        return block.ordered ? (
          <ol key={i} start={block.start === 1 ? undefined : block.start} className={cn('my-2.5 list-decimal space-y-1 pl-6 first:mt-0 last:mb-0', !block.tight && 'space-y-2')}>
            {items}
          </ol>
        ) : (
          <ul key={i} className={cn('my-2.5 list-disc space-y-1 pl-6 first:mt-0 last:mb-0', !block.tight && 'space-y-2')}>
            {items}
          </ul>
        )
      }
      case 'rule':
        return <hr key={i} className="my-4 border-border" />
      case 'table':
        return (
          <div key={i} className="my-3 overflow-x-auto rounded-lg border border-border first:mt-0 last:mb-0">
            <table className="w-full text-left text-13">
              <thead className="bg-surface-2">
                <tr>
                  {block.head.map((cell, k) => (
                    <th key={k} scope="col" className="px-3 py-2 font-semibold text-fg" style={{ textAlign: block.align[k] ?? undefined }}>
                      {inline(cell)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {block.rows.map((row, r) => (
                  <tr key={r}>
                    {row.map((cell, k) => (
                      <td key={k} className="px-3 py-2 align-top" style={{ textAlign: block.align[k] ?? undefined }}>
                        {inline(cell)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )
    }
  })
}

/**
 * Markdown rendered as React elements, never as HTML: raw HTML in the text
 * is shown as it is, and links keep only http:, https:, mailto: and paths
 * of this site. Headings start at h{1 + headingOffset}, below the page's.
 */
export function Markdown({ source, className, headingOffset = 2 }: { source: string; className?: string; headingOffset?: number }) {
  const parsed = useMemo(() => parseMarkdown(source), [source])
  return <div className={cn('min-w-0 text-sm leading-6 wrap-break-word text-fg-2', className)}>{blocks(parsed, headingOffset)}</div>
}
