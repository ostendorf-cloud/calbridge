// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { credentials } from '../e2e/fixtures'

test('a second factor completes sign-in in the original tab', async ({ page, request }) => {
  await request.post('/__mock/reset')
  let verified = false
  await page.route('**/v1/me', (route) =>
    verified
      ? route.continue()
      : route.fulfill({
          status: 401,
          contentType: 'application/problem+json',
          json: { status: 401, title: 'Sign in', type: 'about:blank', code: 'unauthenticated' },
        }),
  )
  await page.route('**/auth/v1/sessions/current', (route) =>
    verified ? route.continue() : route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
  )
  const challenge = 'C'.repeat(43)
  await page.route('**/auth/v1/sessions', (route) =>
    route.fulfill({
      status: 202,
      json: { challenge, expires_at: new Date(Date.now() + 300000).toISOString() },
    }),
  )
  await page.route('**/auth/v1/sessions/complete', (route) => {
    expect(route.request().postDataJSON()).toMatchObject({ challenge, totp_code: '123456' })
    verified = true
    return route.fulfill({ json: { id: '0197f2a0-0000-7000-8000-000000000001', email: 'demo@example.org' } })
  })
  await page.goto('/en-US/sign-in')
  await credentials(page, 'demo@example.org')
  const dialog = page.locator('form')
  await dialog.getByLabel('Authenticator code').first().pressSequentially('123456')
  expect(page.url()).not.toContain(challenge)
  await dialog.getByRole('button', { name: 'Verify code' }).click()
  await expect(page).toHaveURL(/calendars$/)
  expect(verified).toBe(true)
  await expect(page.locator('main h1')).toBeFocused()
})
