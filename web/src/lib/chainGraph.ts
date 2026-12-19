// The layout of the chains graph (docs/chains.md): jobs left to right,
// each one a column after the jobs it must follow. A small layered layout
// in the spirit of Sugiyama's: connected groups, longest-path layers, then
// a few barycenter sweeps to cross fewer links.

import type { ChainGraph, ChainState } from './types'

/** The broken states, as the list of chains counts them. */
export const BROKEN: ChainState[] = ['missed', 'after_failure']

/** The graph's chains and jobs once the filters are applied: a host (either end of a chain) and the broken chains only. */
export function filterGraph(graph: ChainGraph, host: number | null, brokenOnly: boolean): ChainGraph {
  const jobs = new Map(graph.nodes.map((n) => [n.id, n]))
  const edges = graph.edges.filter(
    (e) =>
      (!brokenOnly || BROKEN.includes(e.state)) &&
      (host === null || jobs.get(e.upstream)?.host_id === host || jobs.get(e.downstream)?.host_id === host),
  )
  const used = new Set(edges.flatMap((e) => [e.upstream, e.downstream]))
  return { nodes: graph.nodes.filter((n) => used.has(n.id)), edges }
}

export interface GraphLink {
  from: number
  to: number
}

/** One connected group of jobs: its columns, top to bottom. */
export interface GraphGroup {
  /** The group's job ids. */
  nodes: number[]
  /** layers[i] is column i, its jobs from top to bottom. */
  layers: number[][]
}

/** Barycenter sweeps: enough for the small graphs chains make. */
const SWEEPS = 4

/** Connected groups of jobs, the largest first (ties: the smallest id first). */
export function groupsOf(nodes: number[], links: GraphLink[]): number[][] {
  const parent = new Map<number, number>()
  for (const n of nodes) parent.set(n, n)
  const find = (n: number): number => {
    let root = n
    while (parent.get(root) !== root) root = parent.get(root)!
    // Path compression.
    let at = n
    while (parent.get(at) !== root) {
      const next = parent.get(at)!
      parent.set(at, root)
      at = next
    }
    return root
  }
  for (const { from, to } of links) {
    if (!parent.has(from) || !parent.has(to)) continue
    const a = find(from)
    const b = find(to)
    if (a !== b) parent.set(Math.max(a, b), Math.min(a, b))
  }
  const groups = new Map<number, number[]>()
  for (const n of [...nodes].sort((a, b) => a - b)) {
    const root = find(n)
    const g = groups.get(root)
    if (g) g.push(n)
    else groups.set(root, [n])
  }
  return [...groups.values()].sort((a, b) => b.length - a.length || a[0]! - b[0]!)
}

/**
 * The column of each job: 0 for a job that follows none, else one more
 * than the furthest job it follows. The server refuses loops; should one
 * be there all the same, it is broken at its smallest job, so this always
 * ends.
 */
export function layersOf(nodes: number[], links: GraphLink[]): Map<number, number> {
  const known = new Set(nodes)
  const preds = new Map<number, number[]>()
  const succs = new Map<number, number[]>()
  for (const n of nodes) {
    preds.set(n, [])
    succs.set(n, [])
  }
  for (const { from, to } of links) {
    if (!known.has(from) || !known.has(to) || from === to) continue
    preds.get(to)!.push(from)
    succs.get(from)!.push(to)
  }
  const waiting = new Map<number, number>()
  for (const n of nodes) waiting.set(n, preds.get(n)!.length)
  const layer = new Map<number, number>()
  const ready = nodes.filter((n) => waiting.get(n) === 0).sort((a, b) => a - b)
  while (layer.size < nodes.length) {
    if (ready.length === 0) {
      // A loop: start from its smallest job.
      ready.push(Math.min(...nodes.filter((n) => !layer.has(n))))
    }
    const n = ready.shift()!
    if (layer.has(n)) continue
    let at = 0
    for (const p of preds.get(n)!) {
      const l = layer.get(p)
      if (l !== undefined) at = Math.max(at, l + 1)
    }
    layer.set(n, at)
    for (const s of succs.get(n)!) {
      const left = waiting.get(s)! - 1
      waiting.set(s, left)
      if (left === 0 && !layer.has(s)) ready.push(s)
    }
  }
  return layer
}

/** The mean position of a job's neighbours (undefined: none placed). */
function barycenter(neighbours: number[], position: Map<number, number>): number | undefined {
  let sum = 0
  let count = 0
  for (const n of neighbours) {
    const p = position.get(n)
    if (p !== undefined) {
      sum += p
      count++
    }
  }
  return count ? sum / count : undefined
}

/** Orders each column to cross fewer links: down then up barycenter sweeps. */
export function orderLayers(layers: number[][], links: GraphLink[]): number[][] {
  const preds = new Map<number, number[]>()
  const succs = new Map<number, number[]>()
  for (const { from, to } of links) {
    if (!preds.has(to)) preds.set(to, [])
    if (!succs.has(from)) succs.set(from, [])
    preds.get(to)!.push(from)
    succs.get(from)!.push(to)
  }
  const out = layers.map((l) => [...l])
  const position = new Map<number, number>()
  const place = (layer: number[]) => layer.forEach((n, i) => position.set(n, i))
  out.forEach(place)
  const sortBy = (layer: number[], of: Map<number, number[]>) => {
    const key = new Map<number, number>()
    for (const n of layer) key.set(n, barycenter(of.get(n) ?? [], position) ?? position.get(n)!)
    // Stable: equal keys keep their order.
    return layer.map((n, i) => ({ n, i })).sort((a, b) => key.get(a.n)! - key.get(b.n)! || a.i - b.i).map(({ n }) => n)
  }
  for (let sweep = 0; sweep < SWEEPS; sweep++) {
    for (let i = 1; i < out.length; i++) {
      out[i] = sortBy(out[i]!, preds)
      place(out[i]!)
    }
    for (let i = out.length - 2; i >= 0; i--) {
      out[i] = sortBy(out[i]!, succs)
      place(out[i]!)
    }
  }
  return out
}

/** The crossings between two adjacent columns (for tests and comparisons). */
export function crossings(left: number[], right: number[], links: GraphLink[]): number {
  const l = new Map(left.map((n, i) => [n, i]))
  const r = new Map(right.map((n, i) => [n, i]))
  const pairs = links.filter((e) => l.has(e.from) && r.has(e.to)).map((e) => [l.get(e.from)!, r.get(e.to)!] as const)
  let count = 0
  for (let i = 0; i < pairs.length; i++) {
    for (let j = i + 1; j < pairs.length; j++) {
      const [a1, b1] = pairs[i]!
      const [a2, b2] = pairs[j]!
      if ((a1 - a2) * (b1 - b2) < 0) count++
    }
  }
  return count
}

/** The whole layout: connected groups, each in ordered columns. */
export function layoutGraph(nodes: number[], links: GraphLink[]): GraphGroup[] {
  return groupsOf(nodes, links).map((group) => {
    const inGroup = new Set(group)
    const own = links.filter((e) => inGroup.has(e.from) && inGroup.has(e.to))
    const layer = layersOf(group, own)
    const layers: number[][] = []
    for (const n of group) {
      const l = layer.get(n)!
      while (layers.length <= l) layers.push([])
      layers[l]!.push(n)
    }
    return { nodes: group, layers: orderLayers(layers, own) }
  })
}
