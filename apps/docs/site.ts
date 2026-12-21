// SPDX-License-Identifier: Elastic-2.0

// The public address of the documentation site, with its path. Canonical links, hreflang and the
// pages of the sitemap carry it. The image is built once with a placeholder of static-server,
// which writes the real origin and path when the container starts. A build without the variable
// takes the public address.
//
// The sitemap module adds the base path of the site (NUXT_APP_BASE_URL) to this address, and the
// canonical links do not, so the build writes the path twice into the sitemap. static-server
// folds a doubled base path into one.
export const siteUrl = process.env.CALBRIDGE_DOCS_URL || 'https://docs.calbridge.de'

// The languages of the site. The first is the default language, which has no prefix in its address.
// app.config.ts names the same two in duxt.locales.
export const siteLocales = ['en-US', 'de-DE'] as const

// The links to the imprint and the privacy policy. The image build sets placeholders. A build for
// development takes the defaults. A running image can set a setting empty: the footer shows no link then.
export const legalUrls = {
  imprint: process.env.CALBRIDGE_IMPRINT_URL || 'https://simon-ostendorf.de/imprint',
  privacyPolicy: process.env.CALBRIDGE_PRIVACY_URL || 'https://simon-ostendorf.de/privacy',
}
