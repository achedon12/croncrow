import { useMemo, useState, type ReactNode } from 'react'
import { ArrowRight, CheckCheck, ChevronsUpDown, GitCompareArrows } from 'lucide-react'
import { stripAnsi } from '../../lib/ansi'
import { diffText, foldUnchanged, sideBySide, type DiffLine, type LineDiff } from '../../lib/diff'
import { useRun } from '../../lib/queries'
import { useFormat } from '../../lib/useFormat'
import { useMediaQuery } from '../../lib/useMediaQuery'
import { cn } from '../../lib/cn'
import { useI18n } from '../../i18n/useI18n'
import type { RunWithOutput } from '../../lib/types'
import { Badge, RunStatusBadge } from '../../components/ui/Badge'
import { Callout, ErrorState } from '../../components/ui/States'
import { LoadingRegion, Skeleton } from '../../components/ui/Skeleton'

const runTime = (run: RunWithOutput) => new Date(run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at).getTime()

/** The text compared for a run: its output without colours; nothing for a missed run or a cron-log one. */
function comparable(run: RunWithOutput): string {
  if (run.status === 'missed' || run.source === 'cron-log') return ''
  return stripAnsi(run.output)
}

const ROW_TONE = {
  same: '',
  removed: 'bg-danger-soft',
  added: 'bg-success-soft',
}

const MARK_TONE = {
  same: 'text-fg-3',
  removed: 'text-danger',
  added: 'text-success',
}

const MARK = { same: ' ', removed: '−', added: '+' }

function LineText({ line }: { line: DiffLine }) {
  const { t } = useI18n()
  return (
    <>
      <span aria-hidden="true" className={cn('w-4 shrink-0 select-none text-center', MARK_TONE[line.type])}>
        {MARK[line.type]}
      </span>
      <span className="min-w-0 flex-1 whitespace-pre-wrap break-all pr-3">
        {line.type !== 'same' ? <span className="sr-only">{t(line.type === 'added' ? 'diff.addedLine' : 'diff.removedLine')} </span> : null}
        {line.text === '' ? ' ' : line.text}
      </span>
    </>
  )
}

function Gutter({ value, width }: { value?: number; width: number }) {
  return (
    <span aria-hidden="true" className="tabular shrink-0 select-none pr-2 pl-3 text-right text-fg-3" style={{ width: `${width + 4}ch` }}>
      {value ?? ''}
    </span>
  )
}

/** Old and new line numbers, then the line: the phone layout. */
function UnifiedRows({ lines, width }: { lines: DiffLine[]; width: number }) {
  return lines.map((line, index) => (
    <div key={index} className={cn('flex', ROW_TONE[line.type])}>
      <Gutter value={line.oldLine} width={width} />
      <span aria-hidden="true" className="tabular shrink-0 select-none pr-2 text-right text-fg-3" style={{ width: `${width + 1}ch` }}>
        {line.newLine ?? ''}
      </span>
      <LineText line={line} />
    </div>
  ))
}

function Cell({ line, side, width }: { line?: DiffLine; side: 'left' | 'right'; width: number }) {
  return (
    <div className={cn('flex min-w-0', side === 'right' && 'border-l border-border', line ? ROW_TONE[line.type] : 'bg-surface-2/60')}>
      {line ? (
        <>
          <Gutter value={side === 'left' ? line.oldLine : line.newLine} width={width} />
          <LineText line={line} />
        </>
      ) : null}
    </div>
  )
}

/** The older run on the left, the newer on the right: the desktop layout. */
function SideBySideRows({ lines, width }: { lines: DiffLine[]; width: number }) {
  return sideBySide(lines).map((row, index) => (
    <div key={index} className="grid grid-cols-2">
      <Cell line={row.left} side="left" width={width} />
      <Cell line={row.right} side="right" width={width} />
    </div>
  ))
}

function DiffView({ diff, wide, labels }: { diff: LineDiff; wide: boolean; labels: [ReactNode, ReactNode] }) {
  const { t, tn } = useI18n()
  const blocks = useMemo(() => foldUnchanged(diff.lines), [diff])
  const [open, setOpen] = useState<Set<number>>(() => new Set())
  const width = String(diff.lines.length).length
  const Rows = wide ? SideBySideRows : UnifiedRows

  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface shadow-xs">
      {wide ? (
        <div className="grid grid-cols-2 border-b border-border bg-surface-2/60 text-xs font-medium text-fg-2">
          <div className="truncate px-3 py-2">{labels[0]}</div>
          <div className="truncate border-l border-border px-3 py-2">{labels[1]}</div>
        </div>
      ) : null}
      <div
        role="region"
        aria-label={t('diff.region')}
        // Focusable so the comparison can be scrolled with the keyboard.
        // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
        tabIndex={0}
        className="scroll-thin max-h-[36rem] overflow-y-auto overscroll-contain py-1 font-mono text-[0.8125rem] leading-[1.65] text-fg focus-visible:-outline-offset-2"
      >
        {blocks.map((block, index) =>
          block.kind === 'lines' || open.has(index) ? (
            <Rows key={index} lines={block.lines} width={width} />
          ) : (
            <button
              key={index}
              type="button"
              onClick={() => setOpen((current) => new Set(current).add(index))}
              className="flex w-full items-center gap-2 border-y border-dashed border-border bg-surface-2/50 px-3 py-1 font-sans text-xs text-fg-3 hover:bg-surface-2 hover:text-fg-2"
            >
              <ChevronsUpDown className="size-3.5" aria-hidden="true" />
              {tn('diff.showUnchanged', block.lines.length)}
            </button>
          ),
        )}
      </div>
    </div>
  )
}

function RunLabel({ run, side }: { run: RunWithOutput; side: 'older' | 'newer' }) {
  const { t } = useI18n()
  const f = useFormat()
  const at = run.status === 'missed' ? (run.scheduled_at ?? run.started_at) : run.started_at
  return (
    <div className="min-w-0 flex-1 rounded-lg border border-border bg-surface-2/50 px-3.5 py-2.5">
      <p className="text-xs text-fg-3">{t(side === 'older' ? 'diff.older' : 'diff.newer')}</p>
      <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
        <span className="font-mono text-sm font-medium text-fg">#{run.id}</span>
        <RunStatusBadge status={run.status} />
        <span className="tabular truncate text-13 text-fg-3">{f.shortDateTime(at)}</span>
      </div>
    </div>
  )
}

/** The outputs of two runs of a job, line by line: side by side on wide screens, one column on phones. */
export function RunDiff({ ids }: { ids: [number, number] }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const wide = useMediaQuery('(min-width: 64rem)')
  const first = useRun(ids[0])
  const second = useRun(ids[1])
  // The older run on the left: removed lines are what it had, added lines what the newer one has.
  const swap = first.data && second.data ? runTime(first.data) > runTime(second.data) : false
  const [older, newer] = swap ? [second, first] : [first, second]
  const diff = useMemo(
    () => (older.data && newer.data ? diffText(comparable(older.data), comparable(newer.data)) : null),
    [older.data, newer.data],
  )

  if (older.isPending || newer.isPending)
    return (
      <LoadingRegion label={t('common.loading')}>
        <div className="space-y-3">
          <Skeleton className="h-16 rounded-lg" />
          <Skeleton className="h-72 rounded-xl" />
        </div>
      </LoadingRegion>
    )
  if (older.isError) return <ErrorState error={older.error} onRetry={() => older.refetch()} />
  if (newer.isError) return <ErrorState error={newer.error} onRetry={() => newer.refetch()} />
  if (!diff) return null

  const runs = [older.data, newer.data]
  const empty = runs.filter((run) => comparable(run) === '')
  const notices: ReactNode[] = []
  for (const run of runs) {
    if (run.output_truncated) {
      notices.push(
        <Callout key={`truncated-${run.id}`} tone="warning">
          {t('diff.truncated', { id: run.id, size: f.bytes(run.output_size) })}
        </Callout>,
      )
    }
  }
  if (empty.length === 1) {
    notices.push(
      <Callout key="empty">
        {t('diff.noOutput', { id: empty[0]!.id })}
      </Callout>,
    )
  }
  if (diff.approximate) notices.push(<Callout key="approximate">{t('diff.approximate')}</Callout>)

  const same = diff.added === 0 && diff.removed === 0

  return (
    <div className="space-y-3">
      <h3 className="flex items-center gap-2 text-sm font-semibold text-fg">
        <GitCompareArrows className="size-4 text-fg-3" aria-hidden="true" />
        {t('diff.title')}
      </h3>
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <RunLabel run={older.data} side="older" />
        <ArrowRight className="hidden size-4 shrink-0 text-fg-3 sm:block" aria-hidden="true" />
        <RunLabel run={newer.data} side="newer" />
      </div>
      {!same ? (
        <p className="flex flex-wrap items-center gap-2" role="status">
          <Badge tone="success">{tn('diff.added', diff.added)}</Badge>
          <Badge tone="danger">{tn('diff.removed', diff.removed)}</Badge>
        </p>
      ) : null}
      {notices}
      {empty.length === 2 ? (
        <p className="rounded-xl border border-dashed border-border-strong px-4 py-8 text-center text-sm text-fg-3">{t('diff.bothEmpty')}</p>
      ) : same ? (
        <Callout icon={CheckCheck} role="status">
          {t('diff.identical')}
        </Callout>
      ) : (
        <DiffView diff={diff} wide={wide} labels={[t('diff.run', { id: older.data.id }), t('diff.run', { id: newer.data.id })]} />
      )}
    </div>
  )
}
