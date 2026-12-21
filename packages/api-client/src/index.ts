// SPDX-License-Identifier: Elastic-2.0

import createClient, { type Middleware } from 'openapi-fetch'
import { errorCodes } from './enums.ts'
import type { components, paths } from './schema'

export * from './enums.ts'
export type { components, paths }
export type Schemas = components['schemas']
export type ErrorCode = Schemas['ErrorCode']
export type Problem = Schemas['Problem']

/** Error thrown for every answer that is a `Problem`. Carries the stable `code`. */
export class ApiError extends Error {
  readonly code: ErrorCode | 'unknown'
  readonly status: number
  readonly problem: Problem | null

  constructor(code: ErrorCode | 'unknown', status: number, message: string, problem: Problem | null) {
    super(message)
    this.name = 'ApiError'
    this.code = code
    this.status = status
    this.problem = problem
  }
}

const knownCodes: readonly string[] = errorCodes

function isProblem(value: unknown): value is Problem {
  if (typeof value !== 'object' || value === null) return false
  const v = value as Record<string, unknown>
  return typeof v.code === 'string' && typeof v.status === 'number' && typeof v.title === 'string'
}

/** Maps a failed response body to a typed error. An unknown code stays readable as `unknown`. */
export function toApiError(status: number, body: unknown): ApiError {
  if (isProblem(body)) {
    const code = knownCodes.includes(body.code) ? body.code : 'unknown'
    return new ApiError(code, status, body.title, body)
  }
  return new ApiError(
    status >= 500 ? 'internal' : 'unknown',
    status,
    `Request failed with status ${status}`,
    null,
  )
}

/**
 * Builds the API client. `apiUrl` is the origin of the API from the runtime
 * settings. The client sends the session cookie and throws an `ApiError` for
 * every answer that is not successful.
 */
function trimSlashes(value: string): string {
  let end = value.length
  while (end > 0 && value[end - 1] === '/') end -= 1
  return value.slice(0, end)
}

export interface ClientOptions {
  /** Replaces the global `fetch`, for tests. */
  fetch?: typeof fetch
  /** Called with the URL of the request when the API answers `unauthenticated`. */
  onUnauthenticated?: (url: string) => void
}

export function createApiClient(apiUrl: string, options: ClientOptions = {}) {
  const client = createClient<paths>({
    baseUrl: trimSlashes(apiUrl),
    credentials: 'include',

    ...(options.fetch ? { fetch: options.fetch } : {}),
  })
  const throwOnProblem: Middleware = {
    async onResponse({ response }) {
      if (response.ok) return undefined
      let body: unknown = null
      try {
        body = await response.clone().json()
      } catch {
        body = null
      }
      const error = toApiError(response.status, body)
      if (error.code === 'unauthenticated') options.onUnauthenticated?.(response.url)
      throw error
    },
  }
  client.use(throwOnProblem)
  return client
}

export type ApiClient = ReturnType<typeof createApiClient>
