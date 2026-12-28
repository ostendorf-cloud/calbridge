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
  await page.goto('/en-US/settings')
  const methods = page.getByRole('region', { name: 'Sign-in methods' })
  await expect(methods.getByRole('listitem')).toHaveCount(2)
  await expect(methods.getByText('Add at least two passkeys')).toBeVisible()

  await page.getByRole('button', { name: 'Add a passkey' }).click()
  await expect(page.getByText('The passkey is added.')).toBeVisible()
  await expect(methods.getByRole('listitem')).toHaveCount(3)
  await expect(methods.getByText('Add at least two passkeys')).toBeHidden()
  await expectAccessible(page)

  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await page.getByRole('button', { name: 'Sign in with a passkey' }).click()
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
})

test('removes a passkey after the question', async ({ page }) => {
  await addAuthenticator(page)
  await page.goto('/en-US/settings')
  const methods = page.getByRole('region', { name: 'Sign-in methods' })
  await expect(methods.getByRole('listitem')).toHaveCount(2)
  await page.getByRole('button', { name: /^Remove the passkey added on/ }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove passkey' }).click()
  await expect(page.getByText('The passkey is removed.')).toBeVisible()
  await expect(methods.getByRole('listitem')).toHaveCount(1)
})
