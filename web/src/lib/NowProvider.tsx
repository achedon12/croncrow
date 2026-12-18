import { useEffect, useState, type ReactNode } from 'react'
import { NowContext } from './now'

export function NowProvider({ children, interval = 30_000 }: { children: ReactNode; interval?: number }) {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const id = window.setInterval(() => setNow(new Date()), interval)
    return () => window.clearInterval(id)
  }, [interval])
  return <NowContext.Provider value={now}>{children}</NowContext.Provider>
}
