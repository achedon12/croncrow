import type { Page } from '@playwright/test'

export const ADMIN = { email: 'admin@example.com', password: 'correct-horse-battery' }

/** Starts the mock API already set up and signed in with ADMIN. */
export async function useReadyMock(page: Page) {
  await page.addInitScript(() => {
    if (!sessionStorage.getItem('croncrow.e2e.seeded')) {
      sessionStorage.setItem('croncrow.e2e.seeded', '1')
      localStorage.setItem('croncrow.mock.preset', 'ready')
    }
  })
}
