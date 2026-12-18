import { createContext } from 'react'

export type ThemeChoice = 'light' | 'dark' | 'system'
export type ResolvedTheme = 'light' | 'dark'

export interface ThemeState {
  theme: ThemeChoice
  resolved: ResolvedTheme
  setTheme: (theme: ThemeChoice) => void
}

export const ThemeContext = createContext<ThemeState | null>(null)
export const THEME_STORAGE_KEY = 'croncrow.theme'
export const THEME_COLORS: Record<ResolvedTheme, string> = { light: '#f5f5f3', dark: '#0f1013' }
