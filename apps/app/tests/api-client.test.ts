// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { ApiError, createApiClient } from '@calbridge/api-client'

describe('the API client', () => {
  it('sends the cookies and throws the code of a problem', async () => {
    let credentials: RequestCredentials | undefined
    const fetchImpl = (async (request: Request) => {
      credentials = request.credentials
      return new Response(
        JSON.stringify({
          type: 'about:blank',
          title: 'Sign in to continue',
          status: 401,
          code: 'unauthenticated',
        }),
        { status: 401, headers: { 'Content-Type': 'application/problem+json' } },
      )
    }) as unknown as typeof fetch
    const api = createApiClient('https://api.example.com/', { fetch: fetchImpl })
    const error = await api.GET('/v1/me').catch((e: unknown) => e)
    expect(error).toBeInstanceOf(ApiError)
    expect((error as ApiError).code).toBe('unauthenticated')
    expect(credentials).toBe('include')
  })

  it('keeps the limit of share_limit_reached', async () => {
    const fetchImpl = (async () =>
      new Response(
        JSON.stringify({
          type: 'about:blank',
          title: 'x',
          status: 429,
          code: 'share_limit_reached',
          limit: 'open_offers',
        }),
        { status: 429 },
      )) as unknown as typeof fetch
    const api = createApiClient('https://api.example.com', { fetch: fetchImpl })
    const error = (await api
      .POST('/v1/shares', { body: { email: 'a@example.org', level: 'busy' } })
      .catch((e: unknown) => e)) as ApiError
    expect(error.code).toBe('share_limit_reached')
    expect(error.problem?.limit).toBe('open_offers')
  })

  it('maps an unknown code to unknown', async () => {
    const fetchImpl = (async () =>
      new Response(JSON.stringify({ type: 'x', title: 'x', status: 400, code: 'brand_new' }), {
        status: 400,
      })) as unknown as typeof fetch
    const api = createApiClient('https://api.example.com', { fetch: fetchImpl })
    const error = (await api.GET('/v1/me').catch((e: unknown) => e)) as ApiError
    expect(error.code).toBe('unknown')
  })
})
