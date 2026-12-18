import { createContext, useContext } from 'react'

/** The current time, refreshed every 30 s so relative times stay true without re-renders per component. */
export const NowContext = createContext<Date | null>(null)

export function useNow(): Date {
  return useContext(NowContext) ?? new Date()
}
