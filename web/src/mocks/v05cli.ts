// MSW handlers of the 0.5 command-line work: API token scopes and
// configuration as code (docs/api.md, docs/config-as-code.md).
import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { ApiTokenScope, ConfigChange, ConfigResult } from '../lib/types'
import type { MockDb } from './db'

type Resolver = HttpResponseResolver<Record<string, string>, never>
type Wrap = (resolver: Resolver) => Resolver

const SCOPES: ApiTokenScope[] = ['read', 'runs:output', 'incidents:ack', 'config:write', 'checks:import', 'deploys:write']
const CONFIG_MAX = 1024 * 1024
/** Channel config keys exported as references. */
const SECRET_KEYS = new Set(['secret', 'token', 'user_key', 'headers', 'routing_key', 'api_key', 'config_key', 'urls', 'password'])
const SECRET_URL = new Set(['webhook', 'discord', 'slack', 'teams', 'mattermost'])

/** The reference a channel's secret is exported as. */
export function secretRef(channel: string, key: string) {
  const name = `${channel}_${key}`
    .toUpperCase()
    .replace(/[^A-Z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
  return `\${CRONCROW_CFG_${name}}`
}

const quote = (value: string) => (/^[\w./@:-]+$/.test(value) && !/^(true|false|null|yes|no|\d+)$/i.test(value) ? value : JSON.stringify(value))

function exportYaml(db: MockDb): string {
  const lines = ['# Croncrow configuration', 'version: 1', 'channels:']
  if (!db.state.channels.length) lines[2] = 'channels: []'
  for (const channel of db.state.channels) {
    lines.push(`  - name: ${quote(channel.name)}`, `    type: ${channel.type}`, `    enabled: ${channel.enabled}`)
    lines.push(`    events: [${channel.events.join(', ')}]`)
    const entries = Object.entries(channel.config).filter(([, value]) => value)
    if (entries.length) {
      lines.push('    config:')
      for (const [key, value] of entries) {
        const secret = SECRET_KEYS.has(key) || (key === 'url' && SECRET_URL.has(channel.type))
        lines.push(`      ${key}: ${secret ? `'${secretRef(channel.name, key)}'` : quote(value)}`)
      }
    }
  }
  return `${lines.join('\n')}\n`
}

/** The channels a file names: enough for the demo's diff. */
function namedChannels(yaml: string): string[] {
  const section = yaml.split(/^channels:/m)[1]?.split(/^\S/m)[0] ?? ''
  return [...section.matchAll(/^ {2}- name: *['"]?([^'"\n]+?)['"]? *$/gm)].map((m) => m[1]!.trim())
}

function plan(db: MockDb, yaml: string, prune: boolean): { problems: string[] } | ConfigResult {
  if (!/^version: *1\b/m.test(yaml)) return { problems: ['version: must be 1'] }
  const refs = [...yaml.matchAll(/\$\{([^}]*)\}/g)].map((m) => m[1]!)
  const bad = refs.find((name) => !/^CRONCROW_CFG_[A-Z0-9_]{1,100}$/.test(name))
  if (bad !== undefined) return { problems: [`\${${bad}}: a reference must be the whole value, \${CRONCROW_CFG_<NAME>}`] }
  const changes: ConfigChange[] = []
  let unchanged = 0
  const hasChannels = /^channels:/m.test(yaml)
  const names = namedChannels(yaml)
  for (const name of names) {
    if (db.state.channels.some((c) => c.name === name)) unchanged++
    else changes.push({ kind: 'channel', key: name, action: 'create' })
  }
  if (prune && hasChannels) {
    for (const channel of db.state.channels) if (!names.includes(channel.name)) changes.push({ kind: 'channel', key: channel.name, action: 'delete' })
  }
  const count = (action: ConfigChange['action']) => changes.filter((c) => c.action === action).length
  return { dry_run: true, prune, applied: false, changes, created: count('create'), updated: count('update'), deleted: count('delete'), unchanged }
}

export function v05CliHandlers(db: MockDb, adminOnly: Wrap) {
  const owner = () => db.state.users[0]?.email ?? ''
  return [
    http.get(
      '/api/api-tokens',
      adminOnly(() => HttpResponse.json(db.state.apiTokens.map((t) => ({ scopes: ['read'], owner: '', ...t })))),
    ),
    http.post(
      '/api/api-tokens',
      adminOnly(async ({ request }) => {
        const body = (await request.json()) as { name?: string; scopes?: string[] }
        const name = (body.name ?? '').trim()
        if (!name || name.length > 100) return HttpResponse.json({ error: 'name must be 1 to 100 characters' }, { status: 400 })
        const asked = body.scopes ?? []
        if (asked.some((s) => !SCOPES.includes(s as ApiTokenScope))) {
          return HttpResponse.json({ error: 'scopes must be among read, runs:output, incidents:ack, config:write, checks:import and deploys:write' }, { status: 400 })
        }
        const scopes = SCOPES.filter((s) => s === 'read' || asked.includes(s))
        const token = `ccro_${db.newEnrollmentToken().slice(5)}`
        const entry = { id: db.nextId(), name, prefix: token.slice(0, 12), created_at: db.now().toISOString(), last_used_at: null, scopes, owner: owner() }
        db.state.apiTokens.push(entry)
        db.save()
        return HttpResponse.json({ ...entry, token }, { status: 201 })
      }),
    ),

    http.get(
      '/api/config/export',
      adminOnly(
        () =>
          new HttpResponse(exportYaml(db), {
            headers: { 'Content-Type': 'application/yaml', 'Content-Disposition': 'attachment; filename="croncrow.yml"' },
          }),
      ),
    ),
    http.post(
      '/api/config/import',
      adminOnly(async ({ request }) => {
        const url = new URL(request.url)
        const dryRun = url.searchParams.get('dry_run') !== 'false'
        const prune = url.searchParams.get('prune') === 'true'
        const yaml = await request.text()
        if (yaml.length > CONFIG_MAX) return HttpResponse.json({ error: 'the file is too large (1 MB at most)' }, { status: 413 })
        const result = plan(db, yaml, prune)
        if ('problems' in result) return HttpResponse.json({ error: result.problems[0], problems: result.problems }, { status: 400 })
        if (!dryRun) {
          for (const change of result.changes) {
            if (change.kind !== 'channel') continue
            if (change.action === 'delete') db.state.channels = db.state.channels.filter((c) => c.name !== change.key)
            if (change.action === 'create') {
              db.state.channels.push({
                id: db.nextId(),
                type: 'webhook',
                name: change.key,
                config: {},
                events: ['failure'],
                enabled: true,
                tags: [],
                exclude_tags: [],
                created_at: db.now().toISOString(),
                last_sent_at: null,
                last_error: null,
              })
            }
          }
          db.save()
        }
        return HttpResponse.json({ ...result, dry_run: dryRun, applied: !dryRun && result.changes.length > 0 })
      }),
    ),
  ]
}
