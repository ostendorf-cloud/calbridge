// SPDX-License-Identifier: Elastic-2.0

import { rootPage } from '../../shared/root-page'
import type { Settings } from '../../shared/settings'

// Written once at build time: the prerender renders this route into index.html. No server runs.
export default defineEventHandler((event) => {
  setHeader(event, 'Content-Type', 'text/html; charset=utf-8')
  return rootPage(useRuntimeConfig(event).public as unknown as Settings)
})
