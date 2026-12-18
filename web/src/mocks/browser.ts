import { setupWorker } from 'msw/browser'
import { MockDb } from './db'
import { createHandlers } from './handlers'

export async function startMockWorker() {
  const db = new MockDb({ persist: true })
  const worker = setupWorker(...createHandlers(db))
  await worker.start({ onUnhandledFrame: 'bypass', quiet: true })
  if (!db.state.setupDone) {
    // What the real server prints in its log at first start.
    console.info(`Croncrow demo: finish the setup at ${window.location.origin}/setup?token=${db.state.setupToken}`)
  }
}
