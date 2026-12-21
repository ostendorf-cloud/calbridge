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
          environment: 'node',
          include: ['tests/**/*.test.ts'],
          exclude: ['tests/components/**'],
        },
      },
      await defineVitestProject({
        test: {
          name: 'components',
          environment: 'nuxt',
          include: ['tests/components/**/*.test.ts'],
        },
      }),
    ],
  },
})
