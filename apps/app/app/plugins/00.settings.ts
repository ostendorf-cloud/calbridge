// SPDX-License-Identifier: Elastic-2.0

import { createApiClient } from '@calbridge/api-client'

// Loads /config.json before the app starts and builds the API client from it.
export default defineNuxtPlugin({
  name: 'calbridge-settings',
  async setup() {
    let settings: RuntimeSettings
    try {
      settings = await loadSettings(fetch, useRuntimeConfig().app.baseURL)
    } catch (error) {
      throw createError({
        fatal: true,
        statusCode: 500,
        statusMessage: 'settings',
        message: error instanceof Error ? error.message : String(error),
      })
    }
    // A missing session is an answer the pages handle, so the client does nothing special for it.
    const api = createApiClient(settings.api_url)
    return { provide: { settings, api } }
  },
})
