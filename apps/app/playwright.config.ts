// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs against the stack of `task check:app-e2e` (scripts/e2e.py): the built images of the
// web app and the API, the Google stub and PostgreSQL. The script sets the addresses.
const appUrl = process.env.E2E_APP_URL ?? 'http://localhost:3000'

export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  // The tests share one database, so they run one after the other. Each one uses its own e-mail
  // addresses.
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: appUrl,
    trace: 'off',
    launchOptions: {
      args: process.env.E2E_SPKI
        ? [
            '--host-resolver-rules=MAP issuer.test:8443 127.0.0.1:' + process.env.ISSUER_TLS_PORT,
            '--ignore-certificate-errors-spki-list=' + process.env.E2E_SPKI,
          ]
        : [],
    },
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
})
