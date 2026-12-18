import { createContext } from 'react'
import type { Mode, ModeChoice, ThemeName } from './themes'

export interface ThemeState {
  theme: ThemeName
  mode: ModeChoice
  /** The mode actually shown: "system" resolved against the OS setting. */
  resolved: Mode
  setTheme: (theme: ThemeName) => void
  setMode: (mode: ModeChoice) => void
}

export const ThemeContext = createContext<ThemeState | null>(null)
