// SPDX-License-Identifier: Elastic-2.0

// The build-time settings of the landing page, in one place. The page, the sitemap and the
// canonical links read the addresses from here, and nothing else holds an address.
//
// The image is built once. Its build sets every variable to a placeholder of the file server, and
// the file server writes the real value into the files when the container starts. A build for
// development or for the tests takes the defaults below.

export const locales = ['en-US', 'de-DE'] as const
export type LocaleCode = (typeof locales)[number]
export const defaultLocale: LocaleCode = 'en-US'

export interface Settings {
  /** The public address of this site, with its path. Canonical links, alternate links and the sitemap carry it. */
  siteUrl: string
  /** The documentation site. The buttons and the links to the pages of the documentation use it. */
  docsUrl: string
  /** The source repository. */
  repositoryUrl: string
  /** The imprint and the privacy policy, hosted by the operator. A running image can set them empty: no link then. */
  imprintUrl: string
  privacyUrl: string
  /** The sitemap of the documentation when it shares the host of this site, for robots.txt. Empty means none. */
  docsSitemap: string
  /** The base path in the files the build writes by hand: the root page. Empty at the root of a host. */
  basePath: string
}

const defaults: Settings = {
  siteUrl: 'https://calbridge.de',
  docsUrl: 'https://docs.calbridge.de',
  repositoryUrl: 'https://github.com/ostendorf-cloud/calbridge',
  imprintUrl: 'https://simon-ostendorf.de/imprint',
  privacyUrl: 'https://simon-ostendorf.de/privacy',
  docsSitemap: '',
  basePath: '',
}

// The environment variable of each setting.
export const variables: Record<keyof Settings, string> = {
  siteUrl: 'CALBRIDGE_LANDING_URL',
  docsUrl: 'CALBRIDGE_DOCS_URL',
  repositoryUrl: 'CALBRIDGE_REPOSITORY_URL',
  imprintUrl: 'CALBRIDGE_IMPRINT_URL',
  privacyUrl: 'CALBRIDGE_PRIVACY_URL',
  docsSitemap: 'CALBRIDGE_DOCS_SITEMAP',
  basePath: 'CALBRIDGE_LANDING_BASE',
}

// A setting that may be empty, and a setting that is a plain value and no address.
const optional: (keyof Settings)[] = ['imprintUrl', 'privacyUrl', 'docsSitemap', 'basePath']
const plain: (keyof Settings)[] = ['docsSitemap', 'basePath']

/** Checks that a value is an http or https address and returns it without a trailing slash. */
export function normalizeUrl(name: string, value: string): string {
  let url: URL
  try {
    url = new URL(value)
  } catch {
    throw new Error(`${name} is not an address: ${value}`)
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new Error(`${name} must start with http:// or https://: ${value}`)
  }
  if (url.search !== '' || url.hash !== '') {
    throw new Error(`${name} must have no query and no fragment: ${value}`)
  }
  return value.replace(/\/+$/, '')
}

/** Reads the settings from the environment of the build. An empty variable counts as unset. */
export function readSettings(env: Record<string, string | undefined>): Settings {
  const result = { ...defaults }
  for (const key of Object.keys(variables) as (keyof Settings)[]) {
    const name = variables[key]
    const value = env[name]?.trim()
    if (!value && optional.includes(key)) {
      result[key] = defaults[key]
    } else if (plain.includes(key)) {
      result[key] = value ?? ''
    } else {
      result[key] = normalizeUrl(name, value || defaults[key])
    }
  }
  return result
}

/** The address of a page of the documentation, or null when the documentation is not set. */
export function docsLink(settings: Settings, locale: string, path = ''): string | null {
  if (settings.docsUrl === '') return null
  const prefix = locale === defaultLocale ? '' : `/${locale}`
  return `${settings.docsUrl}${prefix}${path}`
}

/** The address of this site in one locale. */
export function pageUrl(settings: Settings, locale: string): string {
  return `${settings.siteUrl}/${locale}`
}

/** The address of the license file in the repository. */
export function licenseUrl(settings: Settings): string {
  return `${settings.repositoryUrl}/blob/main/LICENSE`
}
