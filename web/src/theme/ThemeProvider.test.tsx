import { afterEach, describe, expect, it } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ThemeProvider } from './ThemeProvider'
import { useTheme } from './useTheme'
import { readSavedAppearance, THEMES } from './themes'

function Probe() {
  const { theme, mode, resolved, setTheme, setMode } = useTheme()
  return (
    <div>
      <p data-testid="state">{`${theme} ${mode} ${resolved}`}</p>
      <button type="button" onClick={() => setTheme('dusk')}>dusk</button>
      <button type="button" onClick={() => setMode('dark')}>dark</button>
      <button type="button" onClick={() => setMode('system')}>system</button>
    </div>
  )
}

describe('appearance', () => {
  afterEach(() => {
    delete document.documentElement.dataset.theme
    delete document.documentElement.dataset.mode
  })

  it('reads saved choices, with the old single setting migrated to a mode', () => {
    const store = (values: Record<string, string>) => ({ getItem: (key: string) => values[key] ?? null })
    expect(readSavedAppearance(store({}))).toEqual({ theme: 'crow', mode: 'system' })
    expect(readSavedAppearance(store({ 'croncrow.theme': 'fjord', 'croncrow.mode': 'dark' }))).toEqual({ theme: 'fjord', mode: 'dark' })
    expect(readSavedAppearance(store({ 'croncrow.theme': 'dark' }))).toEqual({ theme: 'crow', mode: 'dark' })
    expect(readSavedAppearance(store({ 'croncrow.theme': 'neon', 'croncrow.mode': 'dim' }))).toEqual({ theme: 'crow', mode: 'system' })
    expect(THEMES).toHaveLength(5)
  })

  it('applies and saves the theme and the mode on <html>', async () => {
    const user = userEvent.setup()
    localStorage.setItem('croncrow.theme', 'forest')
    render(
      <ThemeProvider>
        <Probe />
      </ThemeProvider>,
    )
    expect(screen.getByTestId('state')).toHaveTextContent('forest system light')
    expect(document.documentElement.dataset.theme).toBe('forest')
    expect(document.documentElement.dataset.mode).toBe('light')

    await user.click(screen.getByRole('button', { name: 'dusk' }))
    await user.click(screen.getByRole('button', { name: 'dark' }))
    expect(document.documentElement.dataset.theme).toBe('dusk')
    expect(document.documentElement.dataset.mode).toBe('dark')
    expect(document.documentElement.style.colorScheme).toBe('dark')
    expect(localStorage.getItem('croncrow.theme')).toBe('dusk')
    expect(localStorage.getItem('croncrow.mode')).toBe('dark')
  })

  it('follows the system in system mode', async () => {
    const listeners: ((event: MediaQueryListEvent) => void)[] = []
    const original = window.matchMedia
    window.matchMedia = ((query: string) => ({
      matches: false,
      media: query,
      addEventListener: (_: string, listener: (event: MediaQueryListEvent) => void) => listeners.push(listener),
      removeEventListener: () => {},
    })) as unknown as typeof window.matchMedia
    try {
      render(
        <ThemeProvider>
          <Probe />
        </ThemeProvider>,
      )
      expect(document.documentElement.dataset.mode).toBe('light')
      act(() => listeners.forEach((listener) => listener({ matches: true } as MediaQueryListEvent)))
      expect(document.documentElement.dataset.mode).toBe('dark')
      expect(screen.getByTestId('state')).toHaveTextContent('crow system dark')
    } finally {
      window.matchMedia = original
    }
  })
})
