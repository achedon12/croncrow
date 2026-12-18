import { defineConfig, devices } from '@playwright/test'

// Two targets:
// - "mock": the UI served by `vite --mode mock`, answering /api from in-browser fixtures.
// - "real": a running croncrow server (E2E_BASE_URL, e.g. http://127.0.0.1:18080),
//   fed by the fake agent from ../e2e/fake-agent.mjs.
const MOCK_PORT = Number(process.env.E2E_MOCK_PORT ?? 5180)
const realUrl = process.env.E2E_BASE_URL

export default defineConfig({
  testDir: './e2e',
  outputDir: './test-results',
  fullyParallel: false,
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  forbidOnly: Boolean(process.env.CI),
  timeout: 30_000,
  expect: { timeout: 7_000 },
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    locale: 'en-US',
    timezoneId: 'Europe/Paris',
  },
  projects: [
    {
      name: 'mock',
      testMatch: ['mock/**/*.spec.ts', 'screenshots.spec.ts'],
      use: { ...devices['Desktop Chrome'], baseURL: `http://localhost:${MOCK_PORT}` },
    },
    ...(realUrl
      ? [
          {
            name: 'real',
            testMatch: 'real/**/*.spec.ts',
            use: { ...devices['Desktop Chrome'], baseURL: realUrl },
          },
        ]
      : []),
  ],
  webServer: realUrl && process.env.E2E_ONLY_REAL
    ? undefined
    : {
        command: `npx vite --mode mock --port ${MOCK_PORT} --strictPort`,
        url: `http://localhost:${MOCK_PORT}`,
        reuseExistingServer: !process.env.CI,
        timeout: 60_000,
      },
})
