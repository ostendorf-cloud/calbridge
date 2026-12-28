// SPDX-License-Identifier: Elastic-2.0

import { execFileSync } from 'node:child_process'
import { defineConfig, devices } from '@playwright/test'

/** A port that is free now. It is picked once per run; the workers read it from the environment. */
function freePort(): string {
  const script =
    "const s=require('node:net').createServer();s.listen(0,'127.0.0.1',()=>{console.log(s.address().port);s.close()})"
  return execFileSync(process.execPath, ['-e', script], { encoding: 'utf8' }).trim()
}

process.env.E2E_DOCS_PORT ||= freePort()
const site = `http://127.0.0.1:${process.env.E2E_DOCS_PORT}`

export default defineConfig({
  testDir: 'e2e',
  use: { baseURL: site },
  projects: [{ name: 'chromium', use: devices['Desktop Chrome'] }],
  webServer: {
    command: 'node e2e/static-server.ts',
    url: site,
    reuseExistingServer: false,
  },
})
