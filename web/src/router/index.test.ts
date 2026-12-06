// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'

import { createAppRouter } from './index'

// The router has no navigation guard. Each signed-in view proves its own
// session on mount, GET /api/v1/me, and sends a 401 to the login page.
// AccountView.test.ts covers that redirect.
describe('app router', () => {
  it('has a named account route at /account', () => {
    const router = createAppRouter()
    const route = router.getRoutes().find((r) => r.name === 'account')

    expect(route?.path).toBe('/account')
    expect(router.resolve('/account').name).toBe('account')
    expect(typeof route?.components?.default).toBe('function')
  })
})
