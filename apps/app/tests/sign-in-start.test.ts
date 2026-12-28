// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { identityLinkUrl, signInStartUrl } from '../app/utils/sign-in-start'

it('starts and links OpenID Connect', () => {
  expect(signInStartUrl('https://api.example.com', 'oidc', 'a b')).toBe(
    'https://api.example.com/v1/auth/oidc/start?invitation=a%20b',
  )
  expect(identityLinkUrl('https://api.example.com', 'oidc')).toBe('https://api.example.com/v1/auth/oidc/link')
})

describe('signInStartUrl', () => {
  it('starts the sign-in of the provider', () => {
    expect(signInStartUrl('https://api.example.com', 'google')).toBe(
      'https://api.example.com/v1/auth/google/start',
    )
    expect(signInStartUrl('https://api.example.com', 'apple')).toBe(
      'https://api.example.com/v1/auth/apple/start',
    )
  })

  it('takes the token of an invitation along as a query', () => {
    expect(signInStartUrl('https://api.example.com', 'apple', 'a b&c')).toBe(
      'https://api.example.com/v1/auth/apple/start?invitation=a%20b%26c',
    )
  })
})

describe('identityLinkUrl', () => {
  it('links an identity of the provider', () => {
    expect(identityLinkUrl('https://api.example.com', 'microsoft')).toBe(
      'https://api.example.com/v1/auth/microsoft/link',
    )
  })
})
