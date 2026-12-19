// Builds the API reference page from the OpenAPI document the server
// serves (internal/api/openapi.json) at build time, so the two never drift:
// the operations grouped by tag, each with its access, scopes, parameters,
// request body and responses, then the schemas they use.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { createMarkdownRenderer } from 'vitepress'

const spec = fileURLToPath(new URL('../internal/api/openapi.json', import.meta.url))

export interface Field {
  name: string
  /** `path`, `query` or `header`, for parameters. */
  in?: string
  type: string
  required: boolean
  /** HTML. */
  description: string
}

export interface Body {
  contentType: string
  /** The schema's name, when it is one of the schemas below. */
  schema: string
  type: string
  required: boolean
  fields: Field[]
}

export interface Response {
  status: string
  /** HTML. */
  description: string
  contentType: string
  type: string
  schema: string
}

export interface Operation {
  id: string
  method: string
  path: string
  summary: string
  /** HTML. */
  description: string
  access: string
  scopes: string[]
  parameters: Field[]
  body: Body | null
  responses: Response[]
}

export interface Group {
  tag: string
  slug: string
  /** HTML. */
  description: string
  operations: Operation[]
}

export interface Schema {
  name: string
  /** HTML. */
  description: string
  type: string
  fields: Field[]
}

export interface Reference {
  groups: Group[]
  schemas: Schema[]
}

export declare const data: Reference

type Json = Record<string, any>

const methods = ['get', 'put', 'post', 'delete', 'options', 'head', 'patch', 'trace']

const refName = (ref: string) => ref.replace('#/components/schemas/', '')

/** A schema in a few words: `Job`, `string[]`, `integer | null`… */
export function typeOf(schema: Json | undefined): string {
  if (!schema) return ''
  if (schema.$ref) return refName(schema.$ref)
  if (schema.anyOf || schema.oneOf) return (schema.anyOf ?? schema.oneOf).map(typeOf).join(' | ')
  if (schema.allOf) return schema.allOf.map(typeOf).join(' & ')
  if (schema.enum) return schema.enum.map((v: unknown) => JSON.stringify(v)).join(' | ')
  const types: string[] = Array.isArray(schema.type) ? schema.type : schema.type ? [schema.type] : []
  if (types.length === 0) return 'any'
  return types
    .map((t) => {
      if (t === 'array') {
        const item = typeOf(schema.items)
        return item.includes(' ') ? `(${item})[]` : `${item}[]`
      }
      if (t === 'object' && schema.additionalProperties && typeof schema.additionalProperties === 'object' && !schema.properties) {
        return `{ [key]: ${typeOf(schema.additionalProperties)} }`
      }
      if (t === 'string' && schema.format) return `string (${schema.format})`
      return t
    })
    .join(' | ')
}

/** The fields of an object schema, following references and allOf. */
export function fieldsOf(doc: Json, schema: Json | undefined, seen = new Set<string>()): { name: string; schema: Json; required: boolean }[] {
  if (!schema) return []
  if (schema.$ref) {
    const name = refName(schema.$ref)
    if (seen.has(name)) return []
    seen.add(name)
    return fieldsOf(doc, doc.components?.schemas?.[name], seen)
  }
  if (schema.allOf) return schema.allOf.flatMap((part: Json) => fieldsOf(doc, part, seen))
  if (schema.anyOf) {
    const object = schema.anyOf.find((part: Json) => part.type !== 'null')
    return fieldsOf(doc, object, seen)
  }
  const required = new Set<string>(schema.required ?? [])
  return Object.entries<Json>(schema.properties ?? {}).map(([name, s]) => ({ name, schema: s, required: required.has(name) }))
}

const deref = (doc: Json, v: Json, kind: string): Json =>
  v?.$ref ? doc.components?.[kind]?.[v.$ref.split('/').pop()] ?? {} : v

export const slugify = (s: string) => s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')

export default {
  watchFiles: [spec],
  async load(): Promise<Reference> {
    const md = await createMarkdownRenderer(fileURLToPath(new URL('.', import.meta.url)))
    const inline = (s: string | undefined) => (s ? md.renderInline(s) : '')
    const block = (s: string | undefined) => (s ? md.render(s) : '')
    const doc: Json = JSON.parse(readFileSync(spec, 'utf8'))

    const field = (name: string, schema: Json, required: boolean, where?: string, text?: string): Field => ({
      name,
      ...(where ? { in: where } : {}),
      type: typeOf(schema),
      required,
      description: inline(text ?? schema?.description),
    })

    const groups: Group[] = (doc.tags ?? []).map((t: Json) => ({
      tag: t.name,
      slug: slugify(t.name),
      description: inline(t.description),
      operations: [],
    }))
    const byTag = new Map(groups.map((g) => [g.tag, g]))

    for (const [path, item] of Object.entries<Json>(doc.paths ?? {})) {
      for (const method of methods) {
        const op: Json | undefined = item[method]
        if (!op) continue
        const parameters = [...(item.parameters ?? []), ...(op.parameters ?? [])]
          .map((p: Json) => deref(doc, p, 'parameters'))
          .map((p: Json) => field(p.name, p.schema, !!p.required, p.in, p.description))
        let body: Body | null = null
        if (op.requestBody) {
          const rb = deref(doc, op.requestBody, 'requestBodies')
          const [contentType, media] = Object.entries<Json>(rb.content ?? {})[0] ?? ['', {}]
          body = {
            contentType,
            schema: media.schema?.$ref ? refName(media.schema.$ref) : '',
            type: typeOf(media.schema),
            required: !!rb.required,
            fields: fieldsOf(doc, media.schema).map((f) => field(f.name, f.schema, f.required)),
          }
        }
        const responses: Response[] = Object.entries<Json>(op.responses ?? {}).map(([status, r]) => {
          const res = deref(doc, r, 'responses')
          const [contentType, media] = Object.entries<Json>(res.content ?? {})[0] ?? ['', {}]
          return {
            status,
            description: inline(res.description),
            contentType,
            type: typeOf(media.schema),
            schema: media.schema?.$ref ? refName(media.schema.$ref) : '',
          }
        })
        const operation: Operation = {
          id: op.operationId,
          method: method.toUpperCase(),
          path,
          summary: op.summary ?? '',
          // The access is shown on its own: leave out the line that says it.
          description: block(op.description?.replace(/(^|\n\n)Access: [^\n]*$/, '')),
          access: op['x-croncrow-access'] ?? '',
          scopes: op['x-croncrow-scopes'] ?? [],
          parameters,
          body,
          responses,
        }
        const tag = op.tags?.[0] ?? 'Other'
        if (!byTag.has(tag)) {
          const g = { tag, slug: slugify(tag), description: '', operations: [] }
          groups.push(g)
          byTag.set(tag, g)
        }
        byTag.get(tag)!.operations.push(operation)
      }
    }

    const schemas: Schema[] = Object.entries<Json>(doc.components?.schemas ?? {})
      .map(([name, s]) => ({
        name,
        description: inline(s.description),
        type: s.properties || s.allOf ? 'object' : typeOf(s),
        fields: fieldsOf(doc, s).map((f) => field(f.name, f.schema, f.required)),
      }))
      .sort((a, b) => a.name.localeCompare(b.name))

    return {
      groups: groups.filter((g) => g.operations.length > 0),
      schemas,
    }
  },
}
