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
    const api = createApiClient(location.origin, {
      fetch(request) {
        const req = new Request(request)
        if (req.method !== 'GET') {
          const prefix = accountConfig().csrfCookie + '='
          const value = document.cookie
            .split('; ')
            .find((v) => v.startsWith(prefix))
            ?.slice(prefix.length)
          if (value) req.headers.set('X-CSRF-Token', value)
        }
        return fetch(req)
      },
    })
    return { provide: { settings, api } }
  },
})
