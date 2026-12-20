import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vitepress'

const site = 'https://achedon12.github.io/croncrow/'
const repo = 'https://github.com/achedon12/croncrow'
const dockerHub = 'https://hub.docker.com/r/achedon12/croncrow'
const description = 'Self-hosted monitoring for cron jobs and systemd timers: every scheduled job on every Linux server, on one screen, with run history, missed runs, logs and alerts. Nothing to change on your servers.'

const srcDir = fileURLToPath(new URL('..', import.meta.url))
// The configuration reference (api.md) is written with the server's code: until it
// exists in this copy of the docs, links to it are not reported as dead.
const hasApi = existsSync(`${srcDir}api.md`)

export default defineConfig({
  title: 'Croncrow',
  titleTemplate: ':title · Croncrow',
  description,
  base: '/croncrow/',
  lang: 'en-US',
  cleanUrls: true,
  lastUpdated: true,
  srcExclude: ['README.md', 'docker-hub.md', 'node_modules/**'],
  ignoreDeadLinks: hasApi ? false : [/(^|\/)api(#.*)?$/],
  sitemap: { hostname: site },

  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/croncrow/favicon.svg' }],
    ['link', { rel: 'icon', type: 'image/png', sizes: '32x32', href: '/croncrow/favicon-32.png' }],
    ['link', { rel: 'apple-touch-icon', href: '/croncrow/apple-touch-icon.png' }],
    ['meta', { name: 'theme-color', content: '#16171b' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'Croncrow' }],
    ['meta', { property: 'og:image', content: site + 'og.png' }],
    ['meta', { property: 'og:image:width', content: '1280' }],
    ['meta', { property: 'og:image:height', content: '640' }],
    ['meta', { property: 'og:image:alt', content: 'Croncrow: every scheduled job on every server, on one screen' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ['meta', { name: 'twitter:image', content: site + 'og.png' }],
  ],

  transformHead({ pageData, title, description: pageDescription }) {
    const path = pageData.relativePath.replace(/(^|\/)index\.md$/, '$1').replace(/\.md$/, '')
    const url = site + path
    const head: [string, Record<string, string>, string?][] = [
      ['link', { rel: 'canonical', href: url }],
      ['meta', { property: 'og:url', content: url }],
      ['meta', { property: 'og:title', content: title }],
      ['meta', { property: 'og:description', content: pageDescription }],
      ['meta', { name: 'twitter:title', content: title }],
      ['meta', { name: 'twitter:description', content: pageDescription }],
    ]
    if (path === '') {
      head.push(['script', { type: 'application/ld+json' }, JSON.stringify({
        '@context': 'https://schema.org',
        '@type': 'SoftwareApplication',
        name: 'Croncrow',
        description,
        url: site,
        applicationCategory: 'DeveloperApplication',
        operatingSystem: 'Linux',
        keywords: 'cron monitoring, systemd timer monitoring, crontab dashboard, self-hosted cron monitor, missed cron jobs, open source',
        featureList: 'Discovers crontabs and systemd timers, run history and logs, missed run detection, opt-in full tracking per cron job, alerts by email and webhooks',
        screenshot: site + 'og.png',
        codeRepository: repo,
        sameAs: [repo, dockerHub],
        license: 'https://opensource.org/licenses/MIT',
        offers: { '@type': 'Offer', price: '0', priceCurrency: 'EUR' },
        author: { '@type': 'Person', name: 'Achedon12', url: 'https://github.com/achedon12' },
      })])
    }
    return head
  },

  markdown: {
    theme: { light: 'github-light', dark: 'github-dark' },
    // The docs also read on GitHub, where `../SECURITY.md` is a file of the repository:
    // on the website those links point at GitHub.
    config(md) {
      const render = md.renderer.rules.link_open ?? ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))
      md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
        const href = tokens[idx].attrGet('href')
        if (href?.startsWith('../')) {
          tokens[idx].attrSet('href', `${repo}/blob/develop/${href.replace(/^(\.\.\/)+/, '')}`)
          tokens[idx].attrSet('target', '_blank')
        }
        return render(tokens, idx, options, env, self)
      }
    },
  },

  themeConfig: {
    logo: { light: '/logo.svg', dark: '/logo-dark.svg', alt: '' },
    siteTitle: 'Croncrow',

    nav: [
      { text: 'Guide', link: '/getting-started', activeMatch: '^/(getting-started|agent|ansible|backup-monitoring|cron-helper|windows|macos|freebsd|ssh|kubernetes|nomad|github-actions|gitlab-ci|gitea-actions|push-checks|importers|chains|schedule-history|duplicates|hygiene|saved-views|alerts|tickets|runbooks|live-output|resource-usage|host-health|slo|holidays|ical|deploy-markers|cli|home-assistant|pwa|faq|comparison)' },
      { text: 'Self-hosting', link: '/configuration', activeMatch: '^/(configuration|teams|helm|config-as-code|reverse-proxy|sso|ldap|scim|two-factor|metrics|opentelemetry|export|security|upgrading)' },
      { text: 'Reference', link: '/api', activeMatch: '^/(api|api-reference|api-stability|architecture|contributing|changelog)' },
      { text: "What's new", link: '/versions', activeMatch: '^/versions' },
      {
        text: 'Links',
        items: [
          { text: "What's new", link: '/versions' },
          { text: 'Changelog', link: '/changelog' },
          { text: 'Releases', link: `${repo}/releases` },
          { text: 'Get notified of releases', link: `${repo}/releases.atom` },
          { text: 'Docker Hub', link: dockerHub },
          { text: 'Report a bug', link: `${repo}/issues/new/choose` },
        ],
      },
    ],

    sidebar: [
      {
        text: 'Guide',
        items: [
          { text: 'Getting started', link: '/getting-started' },
          { text: 'The agent', link: '/agent' },
          { text: 'Deploy with Ansible', link: '/ansible' },
          { text: 'Windows servers', link: '/windows' },
          { text: 'macOS', link: '/macos' },
          { text: 'FreeBSD', link: '/freebsd' },
          { text: 'Agentless SSH hosts', link: '/ssh' },
          { text: 'Kubernetes CronJobs', link: '/kubernetes' },
          { text: 'Nomad periodic jobs', link: '/nomad' },
          { text: 'GitHub Actions', link: '/github-actions' },
          { text: 'GitLab CI', link: '/gitlab-ci' },
          { text: 'Gitea and Forgejo Actions', link: '/gitea-actions' },
          { text: 'Push checks', link: '/push-checks' },
          { text: 'Import from Healthchecks.io and Cronitor', link: '/importers' },
          { text: 'Job chains', link: '/chains' },
          { text: 'Schedule history', link: '/schedule-history' },
          { text: 'Duplicates across hosts', link: '/duplicates' },
          { text: 'Crontab hygiene', link: '/hygiene' },
          { text: 'Saved views', link: '/saved-views' },
          { text: 'Alerts', link: '/alerts' },
          { text: 'Runbooks', link: '/runbooks' },
          { text: 'Monitoring backups', link: '/backup-monitoring' },
          { text: 'Live output', link: '/live-output' },
          { text: 'Resource usage', link: '/resource-usage' },
          { text: 'Host health', link: '/host-health' },
          { text: 'Incidents and escalation', link: '/incidents' },
          { text: 'Automatic tickets', link: '/tickets' },
          { text: 'Reliability reports', link: '/reports' },
          { text: 'Reliability objectives', link: '/slo' },
          { text: 'Holidays and freeze periods', link: '/holidays' },
          { text: 'Calendar subscriptions', link: '/ical' },
          { text: 'Deployment markers', link: '/deploy-markers' },
          { text: 'Search', link: '/search' },
          { text: 'Cron expression helper', link: '/cron-helper' },
          { text: 'Status pages', link: '/status-pages' },
          { text: 'Command-line client', link: '/cli' },
          { text: 'App and push notifications', link: '/pwa' },
          { text: 'Home Assistant', link: '/home-assistant' },
          { text: 'FAQ', link: '/faq' },
          { text: 'How it compares', link: '/comparison' },
        ],
      },
      {
        text: 'Self-hosting',
        items: [
          { text: 'Server configuration', link: '/configuration' },
          { text: 'Server on Kubernetes (Helm)', link: '/helm' },
          { text: 'Reverse proxy', link: '/reverse-proxy' },
          { text: 'Single sign-on', link: '/sso' },
          { text: 'LDAP and Active Directory', link: '/ldap' },
          { text: 'Provisioning (SCIM)', link: '/scim' },
          { text: 'Two-factor authentication', link: '/two-factor' },
          { text: 'Backups and restore', link: '/backups' },
          { text: 'Storage and retention', link: '/storage' },
          { text: 'Teams and owners', link: '/teams' },
          { text: 'Audit log', link: '/audit-log' },
          { text: 'Configuration as code', link: '/config-as-code' },
          { text: 'Prometheus metrics', link: '/metrics' },
          { text: 'OpenTelemetry', link: '/opentelemetry' },
          { text: 'Export to Loki and syslog', link: '/export' },
          { text: 'Security model', link: '/security' },
          { text: 'Upgrading', link: '/upgrading' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'Configuration and API', link: '/api' },
          { text: 'API reference', link: '/api-reference' },
          { text: 'API stability', link: '/api-stability' },
          { text: 'Architecture', link: '/architecture' },
          { text: 'Contributing', link: '/contributing' },
          { text: "What's new", link: '/versions' },
          { text: 'Changelog', link: '/changelog' },
        ],
      },
    ],

    socialLinks: [
      { icon: 'github', link: repo },
      { icon: 'docker', link: dockerHub },
    ],

    editLink: {
      pattern: `${repo}/edit/develop/docs/:path`,
      text: 'Edit this page on GitHub',
    },

    search: { provider: 'local' },
    outline: { level: [2, 3] },

    footer: {
      message: 'Released under the MIT License.',
      copyright: 'Copyright © 2026 Achedon12',
    },
  },
})
