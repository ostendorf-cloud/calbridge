// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

// The mock API has no sign-in of Apple, so the test stops at the request the button makes.
test('the invitation page starts the sign-in with Apple with the token', async ({ page }) => {
  await page.route('**/v1/auth/apple/start**', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<title>Apple</title>' }),
  )
  await page.goto('/en-US/invite#token-1')
  const button = page.getByRole('button', { name: 'Sign in with Apple' })
  await expect(button).toBeVisible()
  await expectAccessible(page)

  const request = page.waitForRequest('**/v1/auth/apple/start**')
  await button.click()
  expect(new URL((await request).url()).searchParams.get('invitation')).toBe('token-1')
})
