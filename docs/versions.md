---
title: What's new
description: Croncrow's versions and the main features each one brought, from the changelog.
outline: [2, 2]
---

<script setup>
import { data as versions } from './versions.data'

const dateFormat = new Intl.DateTimeFormat('en', { dateStyle: 'long', timeZone: 'UTC' })
const when = (iso) => dateFormat.format(new Date(iso + 'T00:00:00Z'))
// The main features open; fixes, changes and upgrade notes folded.
const main = (title) => title === 'Added'
</script>

# What's new

Each Croncrow version and what it brought, newest first. This page is built
from the [changelog](./changelog.md), which has every detail; each release's
notes and files are on [GitHub](https://github.com/achedon12/croncrow/releases).
To upgrade, see [Upgrading](./upgrading.md). From 1.0 on, a 1.x release
only adds to what 1.0 offers: [API stability](./api-stability.md) says what
is kept and how deprecations work.

<div v-for="v in versions" :key="v.version" class="cc-version">
  <h2 :id="v.unreleased ? 'upcoming' : 'v' + v.version.replaceAll('.', '-')" tabindex="-1">
    {{ v.unreleased ? 'Upcoming version' : v.version }}
    <Badge v-if="v.unreleased" type="warning" text="unreleased" />
    <Badge v-else-if="v === versions.find((x) => !x.unreleased)" type="tip" text="latest" />
    <a class="header-anchor" :href="'#' + (v.unreleased ? 'upcoming' : 'v' + v.version.replaceAll('.', '-'))" aria-hidden="true">&#8203;</a>
  </h2>
  <p class="cc-version-meta">
    <span v-if="v.unreleased">Not released yet: in development, coming in the next version.</span>
    <span v-else>Released on {{ when(v.date) }}.</span>
    <a :href="v.link" target="_blank" rel="noreferrer">{{ v.unreleased ? 'Changes since the last release' : 'Release on GitHub' }}</a>
  </p>
  <div v-if="v.intro" v-html="v.intro" />
  <template v-for="s in v.sections" :key="s.title">
    <div v-if="main(s.title)" class="cc-version-main" v-html="s.html" />
    <details v-else class="details custom-block">
      <summary>{{ s.title }}</summary>
      <div v-html="s.html" />
    </details>
  </template>
</div>

<style scoped>
.cc-version + .cc-version {
  margin-top: 3rem;
}
.cc-version-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 1rem;
  color: var(--vp-c-text-2);
  font-size: 0.9rem;
}
</style>
