// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs the static build. `task check:landing-e2e` builds first, with the default addresses
// of shared/settings.ts. The settings of a running image, the base path and the empty links are
// tests of the file server and of `task check:image-run`.
const port = 4273
// A second server serves the same files as the file server does for empty legal settings.
const emptyPort = 4274

export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'node e2e/static-server.ts',
      url: `http://127.0.0.1:${port}/en-US`,
      reuseExistingServer: false,
      env: { E2E_LANDING_PORT: String(port) },
    },
    {
      command: 'node e2e/static-server.ts',
      url: `http://127.0.0.1:${emptyPort}/en-US`,
      reuseExistingServer: false,
      env: { E2E_LANDING_PORT: String(emptyPort), E2E_EMPTY_LEGAL: '1' },
    },
  ],
})
