// SPDX-License-Identifier: Elastic-2.0

import { browserHead } from '@calbridge/theme/browser'

export default defineNuxtPlugin(() => {
  const mode = useColorMode()
  const base = useRuntimeConfig().app.baseURL
  useHead(() => browserHead(base, mode.value))
})
