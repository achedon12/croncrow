// The graph of the chains (0.8.0, docs/chains.md): the demo's chains as
// GET /api/chains/graph answers them, each job once with its status.
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { Chain, ChainGraph, ChainGraphJob } from '../lib/types'
import type { MockDb } from './db'
import { chainView } from './v07chains'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

export function chainGraph(db: MockDb): ChainGraph {
  const jobs = db.jobs()
  const now = db.now().getTime()
  const chains = db.state.chains.map((c) => chainView(db, c, jobs, now)).filter((c): c is Chain => c !== null)
  const nodes: ChainGraphJob[] = []
  const seen = new Set<number>()
  for (const c of chains) {
    for (const id of [c.upstream.id, c.downstream.id]) {
      if (seen.has(id)) continue
      seen.add(id)
      const j = jobs.find((x) => x.id === id)!
      nodes.push({
        id: j.id,
        label: j.label,
        hostname: j.hostname,
        host_id: j.host_id,
        team_id: j.team_id ?? 1,
        type: j.type,
        status: j.status,
        last_run_at: j.last_run ? (j.last_run.ended_at ?? j.last_run.started_at) : null,
        removed: j.removed === true,
      })
    }
  }
  nodes.sort((a, b) => a.id - b.id)
  return {
    nodes,
    edges: chains.map((c) => ({
      id: c.id,
      upstream: c.upstream.id,
      downstream: c.downstream.id,
      window_minutes: c.window_minutes,
      state: c.state,
      team_id: c.team_id,
      upstream_run: c.upstream_run,
      downstream_run: c.downstream_run,
    })),
  }
}

export function v08ChainGraphHandlers(db: MockDb, authed: Wrap) {
  return [http.get('/api/chains/graph', authed(() => HttpResponse.json(chainGraph(db))))]
}
