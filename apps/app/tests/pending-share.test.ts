// SPDX-License-Identifier: Elastic-2.0

import { beforeEach, describe, expect, it } from 'vitest'
import { keepPendingShare, takePendingShare } from '../app/utils/pending-share'

class MemoryStorage {
  private data = new Map<string, string>()
  getItem(key: string) {
    return this.data.get(key) ?? null
  }
  setItem(key: string, value: string) {
    this.data.set(key, value)
  }
  removeItem(key: string) {
    this.data.delete(key)
  }
}

describe('the token of a share link during the sign-in', () => {
  beforeEach(() => {
    Object.defineProperty(globalThis, 'sessionStorage', { value: new MemoryStorage(), configurable: true })
  })

  it('is kept and taken once', () => {
    keepPendingShare('abc_DEF-123')
    expect(takePendingShare()).toBe('abc_DEF-123')
    expect(takePendingShare()).toBeNull()
  })

  it('drops a value that is no token', () => {
    sessionStorage.setItem('calbridge_pending_share', '<script>')
    expect(takePendingShare()).toBeNull()
  })

  it('answers null without storage', () => {
    Object.defineProperty(globalThis, 'sessionStorage', {
      get() {
        throw new Error('blocked')
      },
      configurable: true,
    })
    expect(takePendingShare()).toBeNull()
    expect(() => keepPendingShare('abc')).not.toThrow()
  })
})
