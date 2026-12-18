// The colour themes and modes. Their tokens live in src/styles/themes.css.

export const THEMES = ['crow', 'fjord', 'forest', 'dusk', 'mono'] as const
export type ThemeName = (typeof THEMES)[number]

export const MODES = ['light', 'dark', 'system'] as const
export type ModeChoice = (typeof MODES)[number]
export type Mode = Exclude<ModeChoice, 'system'>

export const DEFAULT_THEME: ThemeName = 'crow'
export const THEME_STORAGE_KEY = 'croncrow.theme'
export const MODE_STORAGE_KEY = 'croncrow.mode'

/** Theme names are proper names, the same in every language. */
export const THEME_LABELS: Record<ThemeName, string> = {
  crow: 'Crow',
  fjord: 'Fjord',
  forest: 'Forest',
  dusk: 'Dusk',
  mono: 'Mono',
}

/** The page background of each theme, for <meta name="theme-color">. Kept in step with public/theme-init.js. */
export const THEME_CANVAS: Record<ThemeName, Record<Mode, string>> = {
  crow: { light: '#f4f4f1', dark: '#0c0d10' },
  fjord: { light: '#f2f5f9', dark: '#090e16' },
  forest: { light: '#f2f5f1', dark: '#090e0b' },
  dusk: { light: '#f5f4f8', dark: '#0d0b15' },
  mono: { light: '#f4f4f4', dark: '#000000' },
}

export function isThemeName(value: unknown): value is ThemeName {
  return typeof value === 'string' && (THEMES as readonly string[]).includes(value)
}

export function isModeChoice(value: unknown): value is ModeChoice {
  return typeof value === 'string' && (MODES as readonly string[]).includes(value)
}

/** Reads the saved choices; an older "croncrow.theme" holding light/dark/system is read as the mode. */
export function readSavedAppearance(storage: Pick<Storage, 'getItem'> | null): { theme: ThemeName; mode: ModeChoice } {
  let theme: ThemeName = DEFAULT_THEME
  let mode: ModeChoice = 'system'
  try {
    const savedTheme = storage?.getItem(THEME_STORAGE_KEY)
    const savedMode = storage?.getItem(MODE_STORAGE_KEY)
    if (isThemeName(savedTheme)) theme = savedTheme
    else if (isModeChoice(savedTheme)) mode = savedTheme
    if (isModeChoice(savedMode)) mode = savedMode
  } catch {
    // Storage blocked: defaults.
  }
  return { theme, mode }
}

/** Applies a theme and a mode to <html>, as public/theme-init.js does before the first paint. */
export function applyAppearance(theme: ThemeName, mode: Mode, root: HTMLElement = document.documentElement) {
  root.dataset.theme = theme
  root.dataset.mode = mode
  root.style.colorScheme = mode
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', THEME_CANVAS[theme][mode])
}
