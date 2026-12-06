import { defineConfig, devices } from '@playwright/test'

// Browser end-to-end tests (ADR-0008, updated). They run against the stack that
// scripts/e2e-browser.sh starts in its own compose project; E2E_BASE_URL says
// where its frontend is. One worker and no retries on purpose: tests share one
// database, and a flaky test is fixed, not retried.
const baseURL = process.env.E2E_BASE_URL
if (!baseURL) throw new Error('E2E_BASE_URL is not set: run the suite through `make e2e-browser`')

export default defineConfig({
  testDir: './tests',
  globalSetup: './support/global-setup.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: 90_000,
  expect: { timeout: 20_000 },
  reporter: [['list'], ['html', { open: 'never' }]],
  outputDir: 'test-results',
  use: {
    baseURL,
    testIdAttribute: 'data-test',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
