// SPDX-License-Identifier: Elastic-2.0

import { PiniaColada } from '@pinia/colada'

// Server data goes through Pinia Colada. Pinia holds client state only.
export default defineNuxtPlugin({
  name: 'windkraft-colada',
  dependsOn: ['pinia'],
  setup(nuxtApp) {
    nuxtApp.vueApp.use(PiniaColada, {
      queryOptions: { staleTime: 10_000, gcTime: 5 * 60_000 },
    })
  },
})
