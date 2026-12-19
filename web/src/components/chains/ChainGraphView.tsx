import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router'
import { ArrowRight, Link2, Maximize2 } from 'lucide-react'
import { useChainGraph } from '../../lib/queries'
import { BROKEN, filterGraph, layoutGraph, type GraphGroup } from '../../lib/chainGraph'
import { useMediaQuery } from '../../lib/useMediaQuery'
import { useFormat } from '../../lib/useFormat'
import { useI18n } from '../../i18n/useI18n'
import { cn } from '../../lib/cn'
import type { ChainGraph, ChainGraphEdge, ChainGraphJob, ChainState } from '../../lib/types'
import { Card, Panel } from '../ui/Card'
import { Checkbox, Select } from '../ui/Form'
import { JobStatusBadge } from '../ui/Badge'
import { EmptyState, ErrorState } from '../ui/States'
import { LoadingRegion, SkeletonRows } from '../ui/Skeleton'
import { RelativeTime } from '../ui/RelativeTime'
import { toneText } from '../ui/status'
import { ChainStateBadge } from './ChainStateBadge'
import { CHAIN_STATE } from './chainState'

const STATES: ChainState[] = ['ok', 'waiting', 'idle', 'upstream_failed', 'missed', 'after_failure']

// Node boxes and the space between them, in pixels.
const NODE_W = 208
const NODE_H = 64
const GAP_X = 96
const GAP_Y = 24
const GROUP_GAP = 40

/** Below this width the graph shows as a list. */
const WIDE = '(min-width: 48rem)'

interface Placed {
  job: ChainGraphJob
  x: number
  y: number
}

interface Drawing {
  width: number
  height: number
  nodes: Placed[]
}

/** Where each job's box goes: groups one under the other, columns left to right. */
function draw(groups: GraphGroup[], jobs: Map<number, ChainGraphJob>): Drawing {
  const nodes: Placed[] = []
  let top = 0
  let width = 0
  for (const group of groups) {
    const rows = Math.max(...group.layers.map((l) => l.length))
    const height = rows * NODE_H + (rows - 1) * GAP_Y
    group.layers.forEach((layer, column) => {
      // Each column centred on the group's height.
      const offset = (height - (layer.length * NODE_H + (layer.length - 1) * GAP_Y)) / 2
      layer.forEach((id, row) => {
        nodes.push({ job: jobs.get(id)!, x: column * (NODE_W + GAP_X), y: top + offset + row * (NODE_H + GAP_Y) })
      })
    })
    width = Math.max(width, group.layers.length * NODE_W + (group.layers.length - 1) * GAP_X)
    top += height + GROUP_GAP
  }
  return { width, height: Math.max(0, top - GROUP_GAP), nodes }
}

function NodeBox({ placed }: { placed: Placed }) {
  const { t } = useI18n()
  const { job } = placed
  const status = t(`status.${job.status}`)
  return (
    <Link
      to={`/jobs/${job.id}`}
      className="absolute flex flex-col justify-center gap-1 rounded-lg border border-border bg-surface px-3 py-1.5 text-sm shadow-xs hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
      style={{ left: placed.x, top: placed.y, width: NODE_W, height: NODE_H }}
      aria-label={t('chains.graphNode', { job: job.label, host: job.hostname, status })}
      data-testid="chain-node"
    >
      <span className="flex min-w-0 items-center gap-2">
        <span className="min-w-0 flex-1 truncate font-medium text-fg" translate="no">
          {job.label}
        </span>
        <JobStatusBadge status={job.status} />
      </span>
      <span className="truncate text-xs text-fg-3">
        <span translate="no">{job.hostname}</span>
        {job.removed ? ` · ${t('chains.graphRemoved')}` : null}
      </span>
    </Link>
  )
}

/** A chain's link: a curve from the right of A to the left of B, coloured and marked by its state. */
function EdgeLine({ edge, from, to }: { edge: ChainGraphEdge; from: Placed; to: Placed }) {
  const { tone } = CHAIN_STATE[edge.state]
  const x1 = from.x + NODE_W
  const y1 = from.y + NODE_H / 2
  const x2 = to.x
  const y2 = to.y + NODE_H / 2
  const bend = Math.max(40, Math.abs(x2 - x1) / 2)
  const dashed = edge.state === 'idle' || edge.state === 'waiting'
  return (
    <g className={toneText[tone]} data-state={edge.state}>
      <path
        d={`M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2 - 6} ${y2}`}
        fill="none"
        stroke="currentColor"
        strokeWidth={BROKEN.includes(edge.state) ? 2.5 : 1.75}
        strokeDasharray={dashed ? '5 4' : undefined}
        markerEnd={`url(#chain-arrow-${edge.state})`}
      />
    </g>
  )
}

/** The window and the state of a link, halfway along it (the words are for screen readers and on hover). */
function EdgeLabel({ edge, from, to, label }: { edge: ChainGraphEdge; from: Placed; to: Placed; label: string }) {
  const f = useFormat()
  const { tone, icon: Icon } = CHAIN_STATE[edge.state]
  const x = (from.x + NODE_W + to.x) / 2
  const y = (from.y + to.y + NODE_H) / 2
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      className="absolute inline-flex -translate-x-1/2 -translate-y-1/2 items-center gap-1 rounded-full border border-border bg-surface px-1.5 py-0.5 text-[11px] whitespace-nowrap text-fg-2 shadow-xs"
      style={{ left: x, top: y }}
    >
      <Icon className={cn('size-3 shrink-0', toneText[tone])} aria-hidden="true" strokeWidth={2.25} />
      ≤ {f.minutes(edge.window_minutes)}
    </span>
  )
}

function Diagram({ graph, fit }: { graph: ChainGraph; fit: boolean }) {
  const { t } = useI18n()
  const f = useFormat()
  const box = useRef<HTMLDivElement>(null)
  const [available, setAvailable] = useState(0)
  const jobs = useMemo(() => new Map(graph.nodes.map((n) => [n.id, n])), [graph])
  const drawing = useMemo(
    () =>
      draw(
        layoutGraph(
          graph.nodes.map((n) => n.id),
          graph.edges.map((e) => ({ from: e.upstream, to: e.downstream })),
        ),
        jobs,
      ),
    [graph, jobs],
  )
  useLayoutEffect(() => {
    const el = box.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => setAvailable(el.clientWidth))
    observer.observe(el)
    setAvailable(el.clientWidth)
    return () => observer.disconnect()
  }, [])
  const at = new Map(drawing.nodes.map((p) => [p.job.id, p]))
  const scale = fit && available > 0 && drawing.width > available ? available / drawing.width : 1
  const name = (id: number) => jobs.get(id)?.label ?? ''
  return (
    // Wider than the screen: it scrolls sideways (and with the keyboard, focusing the boxes).
    <div ref={box} className="overflow-x-auto overscroll-x-contain pb-2" data-testid="chain-diagram">
      <div style={{ width: drawing.width * scale, height: drawing.height * scale }}>
        <figure
          aria-label={t('chains.graphLabel')}
          className="relative origin-top-left"
          style={{ width: drawing.width, height: drawing.height, transform: scale !== 1 ? `scale(${scale})` : undefined }}
        >
          <svg className="absolute inset-0 overflow-visible" width={drawing.width} height={drawing.height} aria-hidden="true">
            <defs>
              {STATES.map((s) => (
                // A marker takes its colour from itself, not from the line using it.
                <marker
                  key={s}
                  id={`chain-arrow-${s}`}
                  className={toneText[CHAIN_STATE[s].tone]}
                  viewBox="0 0 10 10"
                  refX="8"
                  refY="5"
                  markerWidth="7"
                  markerHeight="7"
                  orient="auto-start-reverse"
                >
                  <path d="M 0 0 L 10 5 L 0 10 z" fill="currentColor" />
                </marker>
              ))}
            </defs>
            {graph.edges.map((e) => {
              const from = at.get(e.upstream)
              const to = at.get(e.downstream)
              return from && to ? <EdgeLine key={e.id} edge={e} from={from} to={to} /> : null
            })}
          </svg>
          {graph.edges.map((e) => {
            const from = at.get(e.upstream)
            const to = at.get(e.downstream)
            if (!from || !to) return null
            const label = t('chains.graphEdge', {
              upstream: name(e.upstream),
              downstream: name(e.downstream),
              window: f.minutes(e.window_minutes),
              state: t(`chains.state.${e.state}`),
            })
            return <EdgeLabel key={e.id} edge={e} from={from} to={to} label={label} />
          })}
          {drawing.nodes.map((p) => (
            <NodeBox key={p.job.id} placed={p} />
          ))}
        </figure>
      </div>
    </div>
  )
}

function ListEnd({ job }: { job: ChainGraphJob | undefined }) {
  const { t } = useI18n()
  if (!job) return null
  return (
    <span className="flex min-w-0 flex-1 flex-col gap-1">
      <Link to={`/jobs/${job.id}`} className="truncate font-medium text-fg hover:underline" translate="no">
        {job.label}
      </Link>
      <span className="flex flex-wrap items-center gap-1.5 text-xs text-fg-3">
        <JobStatusBadge status={job.status} />
        <span translate="no">{job.hostname}</span>
        {job.last_run_at ? <RelativeTime value={job.last_run_at} /> : <span>{t('chains.graphNeverRan')}</span>}
      </span>
    </span>
  )
}

/** The same graph as a list: each group a disclosure, each chain a line. */
function GraphList({ graph }: { graph: ChainGraph }) {
  const { t, tn } = useI18n()
  const f = useFormat()
  const jobs = useMemo(() => new Map(graph.nodes.map((n) => [n.id, n])), [graph])
  const groups = useMemo(
    () =>
      layoutGraph(
        graph.nodes.map((n) => n.id),
        graph.edges.map((e) => ({ from: e.upstream, to: e.downstream })),
      ),
    [graph],
  )
  // Each group's chains, in the order of its columns.
  const column = new Map<number, number>()
  for (const g of groups) g.layers.forEach((layer, i) => layer.forEach((id) => column.set(id, i)))
  return (
    <ul className="flex flex-col gap-2" data-testid="chain-graph-list">
      {groups.map((g, index) => {
        const ids = new Set(g.nodes)
        const edges = graph.edges
          .filter((e) => ids.has(e.upstream))
          .sort((a, b) => column.get(a.upstream)! - column.get(b.upstream)! || a.id - b.id)
        const broken = edges.filter((e) => BROKEN.includes(e.state)).length
        return (
          <li key={g.nodes[0]}>
            <details open={index < 3} className="group rounded-lg border border-border">
              <summary className="flex cursor-pointer flex-wrap items-center gap-x-2 gap-y-1 rounded-lg px-3 py-2.5 text-sm font-medium text-fg hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
                {t('chains.graphGroup', { n: index + 1 })}
                <span className="text-xs font-normal text-fg-3">
                  {tn('chains.graphGroupJobs', g.nodes.length)} · {tn('chains.count', edges.length)}
                  {broken ? ` · ${tn('chains.brokenCount', broken)}` : ''}
                </span>
              </summary>
              <ul className="divide-y divide-border border-t border-border">
                {edges.map((e) => (
                  <li key={e.id} className="flex flex-col gap-2 px-3 py-2.5 text-sm sm:flex-row sm:items-center">
                    <span className="flex min-w-0 flex-1 items-center gap-2">
                      <ListEnd job={jobs.get(e.upstream)} />
                      <ArrowRight className="size-4 shrink-0 text-fg-3" aria-hidden="true" />
                      <ListEnd job={jobs.get(e.downstream)} />
                    </span>
                    <span className="flex flex-wrap items-center gap-2">
                      <ChainStateBadge state={e.state} />
                      <span className="text-xs text-fg-3">{t('chains.within', { duration: f.minutes(e.window_minutes) })}</span>
                    </span>
                  </li>
                ))}
              </ul>
            </details>
          </li>
        )
      })}
    </ul>
  )
}

function Legend() {
  const { t } = useI18n()
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-fg-3" aria-label={t('chains.graphLegend')} role="group">
      {STATES.map((s) => {
        const { tone } = CHAIN_STATE[s]
        return (
          <span key={s} className="inline-flex items-center gap-1.5">
            <svg width="22" height="8" aria-hidden="true" className={toneText[tone]}>
              <line x1="1" y1="4" x2="21" y2="4" stroke="currentColor" strokeWidth={2} strokeDasharray={s === 'idle' || s === 'waiting' ? '4 3' : undefined} />
            </svg>
            {t(`chains.state.${s}`)}
          </span>
        )
      })}
    </div>
  )
}

/**
 * Every chain of the fleet the caller sees, as a graph: jobs left to
 * right, each after those it must follow, with the status of its latest
 * run; on a phone, or on request, the same as a list.
 */
export function ChainGraphView() {
  const { t } = useI18n()
  const query = useChainGraph()
  const wide = useMediaQuery(WIDE)
  const [asList, setAsList] = useState(false)
  const [fit, setFit] = useState(false)
  const [brokenOnly, setBrokenOnly] = useState(false)
  const [host, setHost] = useState<number | null>(null)
  const graph = query.data
  const hosts = useMemo(() => {
    const seen = new Map<number, string>()
    for (const n of graph?.nodes ?? []) seen.set(n.host_id, n.hostname)
    return [...seen].sort((a, b) => a[1].localeCompare(b[1]))
  }, [graph])
  const shown = useMemo(() => (graph ? filterGraph(graph, host, brokenOnly) : null), [graph, host, brokenOnly])
  if (query.isPending) {
    return (
      <Card>
        <LoadingRegion label={t('common.loading')}>
          <SkeletonRows rows={3} />
        </LoadingRegion>
      </Card>
    )
  }
  if (query.isError || !graph || !shown) {
    return (
      <Card>
        <ErrorState error={query.error} onRetry={() => query.refetch()} />
      </Card>
    )
  }
  if (graph.edges.length === 0) {
    return (
      <Card>
        <EmptyState icon={Link2} title={t('chains.emptyTitle')} body={t('chains.emptyBody')} />
      </Card>
    )
  }
  const list = asList || !wide
  return (
    <Panel
      id="chain-graph"
      title={t('chains.graphTitle')}
      icon={<Link2 className="size-4" aria-hidden="true" />}
      actions={
        <>
          {hosts.length > 1 ? (
            <Select
              aria-label={t('chains.graphHost')}
              value={host ?? ''}
              onChange={(e) => setHost(e.target.value ? Number(e.target.value) : null)}
              wrapperClassName="w-44"
            >
              <option value="">{t('chains.graphAllHosts')}</option>
              {hosts.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </Select>
          ) : null}
          <Checkbox label={t('chains.graphBrokenOnly')} checked={brokenOnly} onChange={(e) => setBrokenOnly(e.target.checked)} />
          {wide ? <Checkbox label={t('chains.graphAsList')} checked={asList} onChange={(e) => setAsList(e.target.checked)} /> : null}
          {wide && !asList ? (
            <Checkbox label={t('chains.graphFit')} icon={Maximize2} checked={fit} onChange={(e) => setFit(e.target.checked)} />
          ) : null}
        </>
      }
    >
      {shown.edges.length === 0 ? (
        <p className="text-sm text-fg-3">{t('chains.graphNoMatch')}</p>
      ) : list ? (
        <GraphList graph={shown} />
      ) : (
        <div className="flex flex-col gap-3">
          <Diagram graph={shown} fit={fit} />
          <Legend />
        </div>
      )}
    </Panel>
  )
}
