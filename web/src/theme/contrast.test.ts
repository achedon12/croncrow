/// <reference types="node" />
import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { THEMES, THEME_CANVAS, type Mode, type ThemeName } from './themes'

const css = readFileSync(resolve(import.meta.dirname, '../styles/themes.css'), 'utf8')
const initScript = readFileSync(resolve(import.meta.dirname, '../../public/theme-init.js'), 'utf8')

// Reads the flat `--name: value;` blocks of themes.css by selector.
function blocks(source: string): { selectors: string[]; vars: Record<string, string> }[] {
  const out: { selectors: string[]; vars: Record<string, string> }[] = []
  const clean = source.replace(/\/\*[\s\S]*?\*\//g, '')
  for (const match of clean.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selectors = match[1]!.split(',').map((s) => s.trim().replace(/"/g, "'"))
    const vars: Record<string, string> = {}
    for (const decl of match[2]!.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) vars[decl[1]!] = decl[2]!.trim()
    out.push({ selectors, vars })
  }
  return out
}

/** The tokens in effect on <html data-theme data-mode>, in cascade order (later, more specific blocks win). */
function tokensFor(theme: ThemeName, mode: Mode): Record<string, string> {
  const wanted = [`[data-mode='${mode}']`, `[data-theme='${theme}']`, `[data-theme='${theme}'][data-mode='${mode}']`]
  const result: Record<string, string> = {}
  for (const selector of wanted) {
    for (const block of blocks(css)) if (block.selectors.includes(selector)) Object.assign(result, block.vars)
  }
  return result
}

function channel(value: number) {
  const c = value / 255
  return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

function luminance(hex: string): number {
  const m = /^#([0-9a-f]{6})$/i.exec(hex)
  if (!m) throw new Error(`not a #rrggbb colour: ${hex}`)
  const n = parseInt(m[1]!, 16)
  return 0.2126 * channel((n >> 16) & 255) + 0.7152 * channel((n >> 8) & 255) + 0.0722 * channel(n & 255)
}

function contrast(a: string, b: string): number {
  const [l1, l2] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (l1 + 0.05) / (l2 + 0.05)
}

// [foreground, background, minimum ratio]. 4.5 for text, 3 for focus rings and icons-only marks.
const PAIRS: [string, string, number][] = [
  ['--fg', '--canvas', 4.5],
  ['--fg', '--surface', 4.5],
  ['--fg', '--surface-2', 4.5],
  ['--fg', '--surface-3', 4.5],
  ['--fg-2', '--surface', 4.5],
  ['--fg-2', '--canvas', 4.5],
  ['--fg-2', '--surface-2', 4.5],
  ['--fg-3', '--surface', 4.5],
  ['--fg-3', '--canvas', 4.5],
  ['--fg-3', '--surface-2', 4.5],
  ['--fg-3', '--nav', 4.5],
  ['--fg-2', '--nav', 4.5],
  ['--accent-fg', '--accent', 4.5],
  ['--accent-fg', '--accent-hover', 4.5],
  ['--accent-text', '--surface', 4.5],
  ['--accent-text', '--canvas', 4.5],
  ['--accent-text', '--accent-soft', 4.5],
  ['--fg', '--accent-soft', 4.5],
  ['--success', '--surface', 4.5],
  ['--success', '--success-soft', 4.5],
  ['--warning', '--surface', 4.5],
  ['--warning', '--warning-soft', 4.5],
  ['--danger', '--surface', 4.5],
  ['--danger', '--danger-soft', 4.5],
  ['--info', '--surface', 4.5],
  ['--info', '--info-soft', 4.5],
  ['--fg', '--danger-soft', 4.5],
  ['--fg', '--warning-soft', 4.5],
  ['--code-fg', '--code-bg', 4.5],
  ['--code-muted', '--code-bg', 4.5],
  ['--code-muted', '--code-bar', 4.5],
  ['--code-fg', '--code-bar', 4.5],
  ['--code-mark-fg', '--code-mark', 4.5],
  ['--code-gutter', '--code-bg', 3],
  ['--focus', '--surface', 3],
  ['--focus', '--canvas', 3],
  ['--border-strong', '--surface', 1.6],
]

const MODES: Mode[] = ['light', 'dark']

describe('theme contrast (WCAG AA)', () => {
  for (const theme of THEMES) {
    for (const mode of MODES) {
      it(`${theme} ${mode}`, () => {
        const tokens = tokensFor(theme, mode)
        const failures: string[] = []
        for (const [fg, bg, min] of PAIRS) {
          expect(tokens[fg], `${fg} missing`).toBeDefined()
          expect(tokens[bg], `${bg} missing`).toBeDefined()
          const ratio = contrast(tokens[fg]!, tokens[bg]!)
          if (ratio < min) failures.push(`${fg} on ${bg}: ${ratio.toFixed(2)} < ${min}`)
        }
        expect(failures).toEqual([])
      })
    }
  }

  it('defines every token in every theme and mode', () => {
    const reference = Object.keys(tokensFor('crow', 'light')).sort()
    expect(reference.length).toBeGreaterThan(30)
    for (const theme of THEMES) for (const mode of MODES) expect(Object.keys(tokensFor(theme, mode)).sort()).toEqual(reference)
  })

  it('keeps the theme-color values in step with the stylesheet and the pre-paint script', () => {
    for (const theme of THEMES) {
      for (const mode of MODES) {
        expect(tokensFor(theme, mode)['--canvas']).toBe(THEME_CANVAS[theme][mode])
        expect(initScript).toContain(THEME_CANVAS[theme][mode])
      }
    }
  })
})
