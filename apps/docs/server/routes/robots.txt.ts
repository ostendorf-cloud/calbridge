// SPDX-License-Identifier: Elastic-2.0

import { siteUrl } from '../../site'

// Written once at build time: the prerender renders this route into robots.txt. No server runs.
//
// The robots module of the layer answers this address at run time only, and the image has no
// server. The file allows everything and names the sitemap of the site. The address of the sitemap holds the placeholders of the file server, which writes the
// public address when the container starts. A robots.txt counts at the root of a host: when the
// documentation lives below a path, the landing page serves the one that counts and names this
// sitemap.
export default defineEventHandler((event) => {
  setHeader(event, 'Content-Type', 'text/plain; charset=utf-8')
  return `User-agent: *\nAllow: /\n\nSitemap: ${siteUrl}/sitemap_index.xml\n`
})
