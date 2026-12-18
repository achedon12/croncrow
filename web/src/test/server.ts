import { setupServer } from 'msw/node'
import { MockDb, freshState } from '../mocks/db'
import { createHandlers } from '../mocks/handlers'

/** The database behind the mock API; replaced before every test. */
export let db = new MockDb({ state: freshState(new Date(), true) })
export const server = setupServer(...createHandlers(db))

export function resetMockServer(options: { ready?: boolean } = {}) {
  db = new MockDb({ state: freshState(new Date(), options.ready ?? true) })
  server.resetHandlers(...createHandlers(db))
  return db
}
