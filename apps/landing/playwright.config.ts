// SPDX-License-Identifier: Elastic-2.0

import { execFileSync } from 'node:child_process'
import { defineConfig, devices } from '@playwright/test'

/** A port that is free now. It is picked once per run; the workers read it from the environment. */
function freePort(): string {
  const script =
    "const s=require('node:net').createServer();s.listen(0,'127.0.0.1',()=>{console.log(s.address().port);s.close()})"
  return execFileSync(process.execPath, ['-e', script], { encoding: 'utf8' }).trim()
}

process.env.E2E_LANDING_PORT ||= freePort()
const site = `http://127.0.0.1:${process.env.E2E_LANDING_PORT}`
process.env.E2E_LANDING_BARE_PORT ||= freePort()
const bare = `http://127.0.0.1:${process.env.E2E_LANDING_BARE_PORT}`
process.env.E2E_LANDING_DIRECT_PORT ||= freePort()
const direct = `http://127.0.0.1:${process.env.E2E_LANDING_DIRECT_PORT}`

// The suite runs the build of the image. `task check:landing-e2e` builds first. A second server
// serves the same files without the legal addresses and the operator, a third one without Cloudflare.
export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  retries: 0,
  reporter: [['list']],
  use: { baseURL: site, trace: 'off' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    { command: 'node e2e/static-server.ts', url: `${site}/en-US`, reuseExistingServer: false },
    {
      command: 'node e2e/static-server.ts',
      url: `${bare}/en-US`,
      env: { E2E_LANDING_PORT: process.env.E2E_LANDING_BARE_PORT, E2E_LANDING_BARE: '1' },
      reuseExistingServer: false,
    },
    {
      command: 'node e2e/static-server.ts',
      url: `${direct}/en-US`,
      env: { E2E_LANDING_PORT: process.env.E2E_LANDING_DIRECT_PORT, E2E_LANDING_DIRECT: '1' },
      reuseExistingServer: false,
    },
  ],
})
