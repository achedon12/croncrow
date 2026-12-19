---
title: API reference
description: Every route of Croncrow's API, with its access, token scopes, parameters, request body and responses, from the OpenAPI document the server serves.
outline: [2, 2]
---

<script setup>
import { data } from './api-reference.data'

const schemaNames = new Set(data.schemas.map((s) => s.name))
const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
// A type with links to the schemas it names.
const typeHtml = (t) =>
  escape(t).replace(/\b[A-Z][A-Za-z0-9]*\b/g, (name) => (schemaNames.has(name) ? `<a href="#schema-${name}">${name}</a>` : name))
const methodType = { GET: 'tip', POST: 'warning', PUT: 'info', PATCH: 'info', DELETE: 'danger' }
</script>

# API reference

Every route of the Croncrow server, built from the
[OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0) document that each server
serves at `/api/openapi.json` (also in the repository, as
[`internal/api/openapi.json`](../internal/api/openapi.json)). Feed that
document to a client generator, Postman, Bruno or any OpenAPI tool; its
`info.version` is the server's version. The [Configuration and API](./api.md)
page explains the rules behind these routes: limits, validation, secrets and
what each field means.

**Access** says who may call a route, as the server's route table declares it:

| Access | Who |
|---|---|
| `public` | Anyone; the route checks what it needs itself (a setup token, credentials, a secret in the URL…) |
| `agent` | An agent, with its host's API key |
| `read` | Any signed-in user, or any [API token](./api.md#api-tokens) |
| `user` | Any signed-in user |
| `team` | Any signed-in user; the route checks the caller's [role in the team](./teams.md) of what it is about |
| `admin` | A server admin |

With a session, state-changing requests send the `X-CSRF-Token` header.
**Token scopes** are the scopes an API token needs to call the route; routes
without any refuse tokens.

<div v-for="g in data.groups" :key="g.slug" class="cc-group">
  <h2 :id="g.slug" tabindex="-1">
    {{ g.tag }}
    <a class="header-anchor" :href="'#' + g.slug" :aria-label="'Permalink to ' + g.tag">&#8203;</a>
  </h2>
  <p v-if="g.description" v-html="g.description" />
  <section v-for="op in g.operations" :key="op.id" class="cc-op">
    <h3 :id="op.id" tabindex="-1">
      <Badge :type="methodType[op.method] ?? 'info'" :text="op.method" />
      <code class="cc-path">{{ op.path }}</code>
      <a class="header-anchor" :href="'#' + op.id" :aria-label="'Permalink to ' + op.method + ' ' + op.path">&#8203;</a>
    </h3>
    <p class="cc-summary">{{ op.summary }}</p>
    <p class="cc-meta">
      <span>Access: <code>{{ op.access }}</code></span>
      <span v-if="op.scopes.length">Token scopes: <code v-for="s in op.scopes" :key="s">{{ s }}</code></span>
      <span>Operation id: <code>{{ op.id }}</code></span>
    </p>
    <div v-html="op.description" />
    <template v-if="op.parameters.length">
      <h4>Parameters</h4>
      <table>
        <thead><tr><th>Name</th><th>Type</th><th>Description</th></tr></thead>
        <tbody>
          <tr v-for="p in op.parameters" :key="p.in + p.name">
            <td><code>{{ p.name }}</code><span v-if="p.required" class="cc-required" title="required">*</span><span class="cc-in">{{ p.in }}</span></td>
            <td><code v-html="typeHtml(p.type)" /></td>
            <td v-html="p.description" />
          </tr>
        </tbody>
      </table>
    </template>
    <template v-if="op.body">
      <h4>Request body</h4>
      <p class="cc-meta">
        <span><code>{{ op.body.contentType }}</code></span>
        <span v-if="op.body.type"><code v-html="typeHtml(op.body.type)" /></span>
        <span>{{ op.body.required ? 'required' : 'optional' }}</span>
      </p>
      <table v-if="op.body.fields.length">
        <thead><tr><th>Field</th><th>Type</th><th>Description</th></tr></thead>
        <tbody>
          <tr v-for="f in op.body.fields" :key="f.name">
            <td><code>{{ f.name }}</code><span v-if="f.required" class="cc-required" title="required">*</span></td>
            <td><code v-html="typeHtml(f.type)" /></td>
            <td v-html="f.description" />
          </tr>
        </tbody>
      </table>
    </template>
    <h4>Responses</h4>
    <table>
      <thead><tr><th>Status</th><th>Body</th><th>Description</th></tr></thead>
      <tbody>
        <tr v-for="r in op.responses" :key="r.status">
          <td><code>{{ r.status }}</code></td>
          <td><code v-if="r.type" v-html="typeHtml(r.type)" /><span v-else-if="r.contentType">{{ r.contentType }}</span></td>
          <td v-html="r.description" />
        </tr>
      </tbody>
    </table>
  </section>
</div>

<h2 id="schemas" tabindex="-1">Schemas <a class="header-anchor" href="#schemas" aria-label="Permalink to Schemas">&#8203;</a></h2>

The objects the routes take and return. A `*` marks the fields that are
always there (or required, in a request).

<section v-for="s in data.schemas" :key="s.name" class="cc-op">
  <h3 :id="'schema-' + s.name" tabindex="-1">
    {{ s.name }}
    <a class="header-anchor" :href="'#schema-' + s.name" :aria-label="'Permalink to ' + s.name">&#8203;</a>
  </h3>
  <p v-if="s.description" v-html="s.description" />
  <table v-if="s.fields.length">
    <thead><tr><th>Field</th><th>Type</th><th>Description</th></tr></thead>
    <tbody>
      <tr v-for="f in s.fields" :key="f.name">
        <td><code>{{ f.name }}</code><span v-if="f.required" class="cc-required" title="required">*</span></td>
        <td><code v-html="typeHtml(f.type)" /></td>
        <td v-html="f.description" />
      </tr>
    </tbody>
  </table>
  <p v-else><code v-html="typeHtml(s.type)" /></p>
</section>

<style scoped>
.cc-op {
  margin-top: 2rem;
  padding-top: 0.5rem;
  border-top: 1px solid var(--vp-c-divider);
}
.cc-op h3 {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.5rem;
}
.cc-op h3 :deep(.VPBadge) {
  margin: 0;
  font-family: var(--vp-font-family-mono);
}
.cc-path {
  overflow-wrap: anywhere;
}
.cc-op h4 {
  margin: 1.25rem 0 0.25rem;
  font-size: 0.95rem;
  color: var(--vp-c-text-2);
}
.cc-summary {
  margin: 0.5rem 0 0.25rem;
  font-weight: 600;
}
.cc-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 1rem;
  margin: 0.25rem 0;
  color: var(--vp-c-text-2);
  font-size: 0.875rem;
}
.cc-meta code + code {
  margin-left: 0.25rem;
}
.cc-required {
  margin-left: 0.15rem;
  color: var(--vp-c-danger-1);
}
.cc-op td:first-child {
  white-space: nowrap;
}
.cc-in {
  display: block;
  color: var(--vp-c-text-3);
  font-size: 0.8rem;
}
</style>
