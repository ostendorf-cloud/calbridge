// SPDX-License-Identifier: Elastic-2.0

import { robotsTxt } from '../../shared/seo'
import type { Settings } from '../../shared/settings'

// Written once at build time: the prerender renders this route into robots.txt. No server runs.
export default defineEventHandler((event) => {
  setHeader(event, 'Content-Type', 'text/plain; charset=utf-8')
  return robotsTxt(useRuntimeConfig(event).public as unknown as Settings)
})
