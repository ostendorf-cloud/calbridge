// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'

// The browser tests of the views that run on the mock API: the built app and the mock share one
// origin. `task check:app-mock-e2e` builds first. The suite in e2e/ needs the whole stack and runs
// through Compose (`task check:app-e2e`).
const port = Number(process.env.MOCK_API_PORT ?? 4373)

export default defineConfig({
  testDir: 'e2e-mock',
  testMatch: '**/*.spec.ts',
  // The mock keeps its data in memory, so the tests run one after the other and reset it.
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: { baseURL: `http://127.0.0.1:${port}`, trace: 'off' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: 'node mock-api/server.ts',
    url: `http://127.0.0.1:${port}/healthz`,
    reuseExistingServer: false,
    env: { MOCK_API_PORT: String(port), MOCK_STATIC_DIR: '.output/public' },
  },
})
