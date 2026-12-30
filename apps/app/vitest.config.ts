// SPDX-License-Identifier: Elastic-2.0

import { defineConfig } from 'vitest/config'
import { defineVitestProject } from '@nuxt/test-utils/config'

// Two projects: the tests of plain functions run in node, the tests of components mount them in
// the Nuxt environment (happy-dom).
export default defineConfig({
  test: {
    projects: [
      {
        test: {
          name: 'unit',
          alias: {
            '#ui/accounts': new URL(
              './node_modules/@ostendorf-cloud/ui/app/accounts/index.ts',
              import.meta.url,
            ).pathname,
          },
          environment: 'node',
          include: ['tests/**/*.test.ts'],
          exclude: ['tests/components/**'],
        },
      },
      await defineVitestProject({
        test: {
          name: 'components',
          environment: 'nuxt',
          // Not the default directory: `nuxt generate` empties that one, also while the tests read it.
          environmentOptions: {
            nuxt: { overrides: { buildDir: 'node_modules/.cache/nuxt-test' } },
          },
          include: ['tests/components/**/*.test.ts'],
        },
      }),
    ],
  },
})
