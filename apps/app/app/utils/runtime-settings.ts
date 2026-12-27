// SPDX-License-Identifier: Elastic-2.0

/** Settings that differ per deployment. They load at start from `/config.json`. */
export interface RuntimeSettings {
  /** Address of the API, for example `https://api.example.com`. No trailing slash. */
  api_url: string
  /** Address of the imprint, a page of the landing page. */
  imprint_url: string
  /** Address of the privacy policy, a page of the landing page. */
  privacy_url: string
}

export class SettingsError extends Error {
  constructor(message: string) {
    super(message)
    this.name = 'SettingsError'
  }
}

function webAddress(source: Record<string, unknown>, field: string): URL {
  const raw = source[field]
  if (typeof raw !== 'string' || raw.trim() === '') {
    throw new SettingsError(`config.json needs the field ${field}`)
  }
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    throw new SettingsError(`${field} in config.json is not a valid URL`)
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') {
    throw new SettingsError(`${field} in config.json must start with http or https`)
  }
  return url
}

/** Checks the parsed content of `config.json` and returns the settings. */
export function parseSettings(value: unknown): RuntimeSettings {
  if (typeof value !== 'object' || value === null) {
    throw new SettingsError('config.json must be a JSON object')
  }
  const source = value as Record<string, unknown>
  const api = webAddress(source, 'api_url')
  return {
    api_url: api.origin + api.pathname.replace(/\/+$/, ''),
    imprint_url: webAddress(source, 'imprint_url').href,
    privacy_url: webAddress(source, 'privacy_url').href,
  }
}

/**
 * Loads and checks `config.json`, which lives at the root of the app. `base` is the base path of the
 * app with a trailing slash. The browser must not serve the file from a cache.
 */
export async function loadSettings(fetchImpl: typeof fetch = fetch, base = '/'): Promise<RuntimeSettings> {
  const response = await fetchImpl(`${base}config.json`, { cache: 'no-store' })
  if (!response.ok) {
    throw new SettingsError(`config.json answered with status ${response.status}`)
  }
  return parseSettings(await response.json())
}
