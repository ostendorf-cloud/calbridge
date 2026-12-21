// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { loadSettings, parseSettings, SettingsError } from '../app/utils/runtime-settings'

const valid = {
  api_url: 'https://api.example.com/',
  imprint_url: 'https://simon-ostendorf.de/imprint',
  privacy_url: 'https://simon-ostendorf.de/privacy',
}

describe('parseSettings', () => {
  it('reads the three addresses and cuts the trailing slash of the API', () => {
    expect(parseSettings(valid)).toEqual({
      api_url: 'https://api.example.com',
      imprint_url: 'https://simon-ostendorf.de/imprint',
      privacy_url: 'https://simon-ostendorf.de/privacy',
    })
  })

  it.each([
    ['not an object', 'text'],
    ['null', null],
    ['no api_url', { ...valid, api_url: undefined }],
    ['empty api_url', { ...valid, api_url: ' ' }],
    ['api_url without a scheme', { ...valid, api_url: 'api.example.com' }],
    ['api_url with another scheme', { ...valid, api_url: 'ftp://api.example.com' }],
    ['no imprint_url', { ...valid, imprint_url: undefined }],
    ['javascript in privacy_url', { ...valid, privacy_url: 'javascript:alert(1)' }],
  ])('refuses %s', (_name, value) => {
    expect(() => parseSettings(value)).toThrow(SettingsError)
  })
})

describe('loadSettings', () => {
  it('loads config.json under the base path without the cache', async () => {
    let seen: { url: string; cache: RequestCache | undefined } | null = null
    const fetchImpl = (async (url: string, init?: RequestInit) => {
      seen = { url, cache: init?.cache }
      return new Response(JSON.stringify(valid))
    }) as unknown as typeof fetch
    const settings = await loadSettings(fetchImpl, '/app/')
    expect(seen).toEqual({ url: '/app/config.json', cache: 'no-store' })
    expect(settings.api_url).toBe('https://api.example.com')
  })

  it('fails for an answer that is not ok', async () => {
    const fetchImpl = (async () => new Response('', { status: 404 })) as unknown as typeof fetch
    await expect(loadSettings(fetchImpl)).rejects.toThrow('status 404')
  })
})
