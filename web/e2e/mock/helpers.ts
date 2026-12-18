import type { Page } from '@playwright/test'

export const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }
export const SETUP_TOKEN = 'cc-setup-demo-4f7a9c'

/** Starts the mock API already set up and signed in with ADMIN. */
export async function useReadyMock(page: Page) {
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('croncrow.e2e.seeded')) {
      sessionStorage.setItem('croncrow.e2e.seeded', '1')
      localStorage.setItem('croncrow.mock.preset', 'ready')
    }
  })
}
