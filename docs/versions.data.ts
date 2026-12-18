// Builds the "What's new" page from CHANGELOG.md at build time, so the two
// never drift: one entry per `## [x.y.z] - date` section (and the
// `[Unreleased]` one, as the upcoming version), with its subsections
// rendered as HTML.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { createMarkdownRenderer } from 'vitepress'

const changelog = fileURLToPath(new URL('../CHANGELOG.md', import.meta.url))
const repo = 'https://github.com/achedon12/croncrow'

export interface Section {
  title: string
  html: string
}

export interface Version {
  /** `0.1.0`, or `unreleased`. */
  version: string
  /** ISO date, empty while unreleased. */
  date: string
  unreleased: boolean
  /** The GitHub release, or the comparison with the last release. */
  link: string
  /** The intro paragraph, if any. */
  intro: string
  sections: Section[]
}

export declare const data: Version[]

const heading = /^## \[([^\]]+)\](?:\s+-\s+(\d{4}-\d{2}-\d{2}))?\s*$/

/** Splits the changelog into its version sections (pure, for tests). */
export function parseChangelog(text: string): { version: string; date: string; body: string }[] {
  const out: { version: string; date: string; body: string }[] = []
  let current: { version: string; date: string; lines: string[] } | null = null
  for (const line of text.split('\n')) {
    const m = heading.exec(line)
    if (m) {
      if (current) out.push({ version: current.version, date: current.date, body: current.lines.join('\n').trim() })
      current = { version: m[1], date: m[2] ?? '', lines: [] }
      continue
    }
    // Link reference definitions close the last section.
    if (/^\[[^\]]+\]:\s/.test(line)) {
      if (current) out.push({ version: current.version, date: current.date, body: current.lines.join('\n').trim() })
      current = null
      continue
    }
    current?.lines.push(line)
  }
  if (current) out.push({ version: current.version, date: current.date, body: current.lines.join('\n').trim() })
  return out
}

export default {
  watchFiles: [changelog],
  async load(): Promise<Version[]> {
    const md = await createMarkdownRenderer(fileURLToPath(new URL('.', import.meta.url)))
    const versions = parseChangelog(readFileSync(changelog, 'utf8'))
    const released = versions.filter((v) => v.version.toLowerCase() !== 'unreleased')
    const latest = released[0]?.version
    return versions
      .map((v) => {
        const unreleased = v.version.toLowerCase() === 'unreleased'
        const [intro, ...parts] = v.body.split(/^### /m)
        const sections = parts.map((part) => {
          const nl = part.indexOf('\n')
          return { title: part.slice(0, nl).trim(), html: md.render(part.slice(nl + 1).trim()) }
        })
        return {
          version: unreleased ? 'unreleased' : v.version,
          date: v.date,
          unreleased,
          link: unreleased ? (latest ? `${repo}/compare/v${latest}...develop` : repo) : `${repo}/releases/tag/v${v.version}`,
          intro: intro.trim() ? md.render(intro.trim()) : '',
          sections,
        }
      })
      .filter((v) => v.sections.length > 0 || v.intro)
  },
}
