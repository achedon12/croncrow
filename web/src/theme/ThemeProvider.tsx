import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { ThemeContext } from './context'
import {
  MODE_STORAGE_KEY,
  applyAppearance,
  THEME_STORAGE_KEY,
  readSavedAppearance,
  type Mode,
  type ModeChoice,
  type ThemeName,
} from './themes'

const storage = () => (typeof localStorage === 'undefined' ? null : localStorage)
const darkQuery = () => (typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null)

function persist(key: string, value: string) {
  try {
    localStorage.setItem(key, value)
  } catch {
    // Not persisted; the choice still applies to this visit.
  }
}


export function ThemeProvider({ children }: { children: ReactNode }) {
  const [saved] = useState(() => readSavedAppearance(storage()))
  const [theme, setThemeState] = useState<ThemeName>(saved.theme)
  const [mode, setModeState] = useState<ModeChoice>(saved.mode)
  const [systemDark, setSystemDark] = useState(() => darkQuery()?.matches ?? false)

  useEffect(() => {
    const mql = darkQuery()
    if (!mql) return
    const onChange = (event: MediaQueryListEvent) => setSystemDark(event.matches)
    mql.addEventListener('change', onChange)
    return () => mql.removeEventListener('change', onChange)
  }, [])

  const resolved: Mode = mode === 'system' ? (systemDark ? 'dark' : 'light') : mode

  useEffect(() => {
    applyAppearance(theme, resolved)
  }, [theme, resolved])

  const setTheme = useCallback((next: ThemeName) => {
    persist(THEME_STORAGE_KEY, next)
    setThemeState(next)
  }, [])

  const setMode = useCallback((next: ModeChoice) => {
    persist(MODE_STORAGE_KEY, next)
    setModeState(next)
  }, [])

  const value = useMemo(() => ({ theme, mode, resolved, setTheme, setMode }), [theme, mode, resolved, setTheme, setMode])
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}
