// SPDX-License-Identifier: Elastic-2.0
import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

async function signedOut(page: Page) {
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
}

for (const locale of ['en-US', 'de-DE']) {
  test('full-page provider sign-in and cancellation in ' + locale, async ({ page }) => {
    await signedOut(page)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.route('**/auth/v1/sessions/oidc/start', (route) =>
      route.fulfill({
        json: {
          authorization_url: 'https://login.example.org/authorize',
          attempt_id: '0197f2a0-0000-7000-8000-000000000003',
        },
      }),
    )
    await page.route('https://login.example.org/authorize', (route) => route.fulfill({ body: 'Provider' }))
    await page.goto('/' + locale + '/sign-in')
    const button = page.getByRole('button', { name: /Microsoft/ })
    await expect(button).toBeVisible()
    await expectAccessible(page)
    const request = page.waitForRequest('**/auth/v1/sessions/oidc/start')
    await button.click()
    await page.getByRole('dialog').getByRole('button').nth(1).click()
    expect((await request).postDataJSON()).toMatchObject({ provider: 'microsoft', redirect: true })
    await page.waitForURL('https://login.example.org/authorize')
    await page.route('**/auth/v1/oidc/results', (route) =>
      route.fulfill({ status: 403, json: { code: 'oidc_refused' } }),
    )
    await page.goto('/sign-in/return')
    await expect(page.getByText(/canceled|abgebrochen/i).first()).toBeVisible()
  })
  test('provider links use the shared account panel in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.goto('/' + locale + '/settings')
    await expect(page.getByRole('button', { name: /Keycloak/ })).toBeVisible()
    await expect(page.getByRole('button', { name: /Apple/ })).toBeVisible()
    await expect(page.getByRole('button', { name: /Microsoft/ })).toBeVisible()
  })
}
test('only configured providers appear', async ({ page }) => {
  await signedOut(page)
  await page.route('**/auth/v1/sign-in-methods', (route) =>
    route.fulfill({
      json: {
        signup: false,
        signup_mode: 'invitation_only',
        providers: [{ id: 'microsoft', display_name: 'Microsoft', kind: 'microsoft' }],
      },
    }),
  )
  await page.goto('/en-US/sign-in')
  await expect(page.getByRole('button', { name: /Microsoft/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /Google|Apple/ })).toHaveCount(0)
})
