// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'

test('the invitation goes to the shared handler only in the POST body', async ({ page }) => {
  const token = 'A'.repeat(43)
  await page.route('**/v1/me', (route) =>
    route.fulfill({
      status: 401,
      contentType: 'application/problem+json',
      json: { status: 401, title: 'Sign in', type: 'about:blank', code: 'unauthenticated' },
    }),
  )
  await page.route('**/auth/v1/sessions/current', (route) =>
    route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
  )
  await page.route('**/auth/v1/invitations/preview', (route) =>
    route.fulfill({ json: { status: 'open', inviter: 'calbridge', purpose: 'calbridge' } }),
  )
  await page.route('**/auth/v1/sessions/oidc/start', (route) =>
    route.fulfill({ status: 403, json: { code: 'forbidden' } }),
  )
  await page.goto('/invite#' + token)
  const button = page.getByRole('button', { name: /Apple/ })
  await expect(button).toBeVisible()
  expect(page.url()).not.toContain(token)
  const request = page.waitForRequest('**/auth/v1/sessions/oidc/start')
  await button.click()
  await page.getByRole('dialog').getByRole('button').nth(1).click()
  const r = await request
  expect(r.url()).not.toContain(token)
  expect(r.postDataJSON()).toMatchObject({ provider: 'apple', redirect: true, invited_signup: { token } })
})
