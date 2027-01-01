// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

// A passkey is no secure context on an IP address, so these tests open the app as `localhost`. The
// mock answers with the host of the request as the relying party and does not verify an answer.
test.use({ baseURL: `http://localhost:${process.env.MOCK_API_PORT ?? 4373}` })

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

// A virtual authenticator of Chromium: a platform key that holds a resident key and verifies the user.
async function addAuthenticator(page: Page) {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
}

test('adds a passkey in the settings and signs in with it', async ({ page }) => {
  await addAuthenticator(page)
  await page.goto('/en-US/account?panel=passkeys')
  const keys = page.getByRole('button', { name: /^Remove passkey/ })
  await expect(keys).toHaveCount(1)
  await page.getByRole('button', { name: 'Add a passkey' }).click()
  await page.getByRole('dialog').locator('button[type=submit]').click()
  await expect(keys).toHaveCount(2)
  await expectAccessible(page)
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: /Anna Muster/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/sign-in$/)
  await page.getByRole('button', { name: 'Sign in with a passkey' }).click()
  await expect(page).toHaveURL(/calendars$/)
})
test('removes a passkey through the shared panel', async ({ page }) => {
  await page.goto('/en-US/account?panel=passkeys')
  const keys = page.getByRole('button', { name: /^Remove passkey/ })
  await expect(keys).toHaveCount(1)
  await keys.click()
  await page.getByRole('dialog').locator('button[type=submit]').click()
  await expect(keys).toHaveCount(0)
})

test('sidebar sign-out clears calendars before the next account loads', async ({ page }) => {
  await addAuthenticator(page)
  await page.goto('/en-US/account?panel=passkeys')
  await page.getByRole('button', { name: 'Add a passkey' }).click()
  await page.getByRole('dialog').locator('button[type=submit]').click()
  await expect(page.getByRole('button', { name: /^Remove passkey/ })).toHaveCount(2)
  await page.keyboard.press('Escape')
  await page.getByRole('link', { name: 'Calendars' }).click()
  const previous = page.getByText('anna@work.example')
  await expect(previous).toBeVisible()
  await page.getByRole('button', { name: /Anna Muster/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/sign-in$/)
  await page.route('**/v1/me', (route) =>
    route.fulfill({
      json: {
        id: '0197f2a0-0000-7000-8000-000000000003',
        display_name: 'Second Account',
        locale: 'en',
        personal_organization_id: '0197f2a0-0000-7000-8000-000000000004',
      },
    }),
  )
  const grants = Promise.withResolvers<{ items: never[] }>()
  await page.route('**/v1/grants', async (route) => {
    await route.fulfill({ json: await grants.promise })
  })
  await page.getByRole('button', { name: 'Sign in with a passkey' }).click()
  await expect(page).toHaveURL(/calendars$/)
  await expect(page.getByRole('button', { name: /Second Account/ })).toBeVisible()
  await expect(previous).toHaveCount(0)
  await expect(page.getByRole('status', { name: 'Loading' }).first()).toBeVisible()
  grants.resolve({ items: [] })
  await expect(page.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expect(previous).toHaveCount(0)
})
