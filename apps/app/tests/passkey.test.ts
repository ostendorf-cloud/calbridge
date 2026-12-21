// SPDX-License-Identifier: Elastic-2.0

import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  countPasskeys,
  createPasskey,
  getPasskey,
  needsSecondPasskey,
  passkeySupported,
} from '../app/utils/passkey'

afterEach(() => vi.unstubAllGlobals())

const options = { publicKey: { challenge: 'abc' } }

function stubBrowser(credentials: Partial<CredentialsContainer>) {
  vi.stubGlobal('window', {})
  vi.stubGlobal('PublicKeyCredential', {
    parseCreationOptionsFromJSON: (o: unknown) => o,
    parseRequestOptionsFromJSON: (o: unknown) => o,
  })
  vi.stubGlobal('navigator', { credentials })
}

describe('passkeySupported', () => {
  it('is false without a window', () => {
    expect(passkeySupported()).toBe(false)
  })

  it('is false when the browser has no PublicKeyCredential', () => {
    vi.stubGlobal('window', {})
    expect(passkeySupported()).toBe(false)
  })

  it('is false when the JSON helpers are missing', () => {
    vi.stubGlobal('window', { PublicKeyCredential: { parseCreationOptionsFromJSON: () => ({}) } })
    expect(passkeySupported()).toBe(false)
  })

  it('is true with both JSON helpers', () => {
    vi.stubGlobal('window', {
      PublicKeyCredential: {
        parseCreationOptionsFromJSON: () => ({}),
        parseRequestOptionsFromJSON: () => ({}),
      },
    })
    expect(passkeySupported()).toBe(true)
  })
})

describe('the calls to the authenticator', () => {
  const credential = { toJSON: () => ({ id: 'x', type: 'public-key' }) }

  it('returns the JSON of the credential', async () => {
    stubBrowser({ create: () => Promise.resolve(credential as unknown as Credential) })
    expect(await createPasskey(options as never)).toEqual({
      status: 'done',
      credential: { id: 'x', type: 'public-key' },
    })
  })

  it.each(['NotAllowedError', 'AbortError'])('maps %s to cancelled', async (name) => {
    stubBrowser({
      get: () => Promise.reject(new DOMException('no', name)),
      create: () => Promise.reject(new DOMException('no', name)),
    })
    expect(await getPasskey(options as never)).toEqual({ status: 'cancelled' })
    expect(await createPasskey(options as never)).toEqual({ status: 'cancelled' })
  })

  it('maps no credential to cancelled', async () => {
    stubBrowser({ get: () => Promise.resolve(null) })
    expect(await getPasskey(options as never)).toEqual({ status: 'cancelled' })
  })

  it('passes every other error on', async () => {
    stubBrowser({ get: () => Promise.reject(new DOMException('no', 'SecurityError')) })
    await expect(getPasskey(options as never)).rejects.toThrow('no')
  })
})

describe('the passkeys of an account', () => {
  const g = { provider: 'google' as const }
  const p = { provider: 'passkey' as const }

  it('counts only passkeys', () => {
    expect(countPasskeys([g, p, p])).toBe(2)
  })

  it('asks for a second passkey below two', () => {
    expect(needsSecondPasskey([g])).toBe(true)
    expect(needsSecondPasskey([g, p])).toBe(true)
    expect(needsSecondPasskey([g, p, p])).toBe(false)
  })
})
