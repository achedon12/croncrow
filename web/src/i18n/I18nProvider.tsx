import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { I18nContext, type I18n, type Locale } from './context'
import { detectLocale, isLoaded, loadLocale, saveLocale, translate, translatePlural } from './messages'

export function I18nProvider({ children, initialLocale }: { children: ReactNode; initialLocale?: Locale }) {
  const [locale, setLocaleState] = useState<Locale>(() => initialLocale ?? detectLocale())
  const [ready, setReady] = useState(() => isLoaded(locale))

  useEffect(() => {
    document.documentElement.lang = locale
  }, [locale])

  // The first language may still be loading (main.tsx usually waits for it).
  useEffect(() => {
    if (ready) return
    let live = true
    void loadLocale(locale)
      .catch(() => undefined)
      .then(() => live && setReady(true))
    return () => {
      live = false
    }
  }, [locale, ready])

  const setLocale = useCallback((next: Locale) => {
    saveLocale(next)
    // Switch once the messages are there, so the page never shows a mix of languages.
    void loadLocale(next)
      .catch(() => undefined)
      .then(() => setLocaleState(next))
  }, [])

  const value = useMemo<I18n>(
    () => ({
      locale,
      setLocale,
      t: (key, vars) => translate(locale, key, vars),
      tn: (key, count, vars) => translatePlural(locale, key, count, vars),
    }),
    [locale, setLocale],
  )

  if (!ready) return null
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}
