// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible, expectSettingsAccessible } from '../e2e/fixtures'

// The Activity section of the settings page against the mock API. The entries are fixtures: 60 entries make two
// pages of 50 and 10.

const page_ = '/en-US/settings'

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

test('the entries are text, and "Show more" loads the next page', async ({ page }) => {
  await page.goto(page_ + '?tab=activity')
  const section = page.locator('#activity-log')
  await expect(page.getByRole('heading', { name: 'Activity', level: 2 })).toBeVisible()
  const items = section.getByRole('listitem')
  await expect(items).toHaveCount(50)
  await expect(items.nth(0)).toContainText('Ben Beispiel ended the share.')
  await expect(items.nth(1)).toContainText('You changed how much the share with Ben Beispiel shows.')
  await expect(items.nth(2)).toContainText('Ben Beispiel accepted the share.')
  await expect(items.nth(3)).toContainText('You offered to share calendars with someone.')
  await expect(items.nth(4)).toContainText('The offer to Carl Dritter expired.')
  await expect(items.nth(5)).toContainText('You removed a sign-in method.')
  await expect(items.nth(6)).toContainText('You added a sign-in method.')
  await expect(items.nth(7)).toContainText('Something else happened.')
  // No raw code reaches the screen.
  await expect(section).not.toContainText(/\b(share|identity|audit)[._][a-z_]+/)
  await expectAccessible(page)

  await section.getByRole('button', { name: 'Show more' }).click()
  await expect(items).toHaveCount(60)
  await expect(section.getByRole('button', { name: 'Show more' })).toHaveCount(0)
})

test('no entries show the empty state', async ({ page, request }) => {
  const response = await request.put('/__mock/audit-entries', { data: [] })
  expect(response.ok()).toBe(true)
  await page.goto(page_ + '?tab=activity')
  const section = page.locator('#activity-log')
  await expect(section.getByText('No activity yet.')).toBeVisible()
  await expect(section.getByRole('listitem')).toHaveCount(0)
  await expectAccessible(page)
})

test('loading the entries again after a failure gives the focus to the heading', async ({ page }) => {
  let fail = true
  await page.route('**/v1/audit-entries*', (route) =>
    fail
      ? route.fulfill({
          status: 500,
          contentType: 'application/problem+json',
          json: { type: 'about:blank', title: 'x', status: 500, code: 'internal' },
        })
      : route.fallback(),
  )
  await page.goto(page_ + '?tab=activity')
  const section = page.locator('#activity-log')
  const retry = section.getByRole('button', { name: 'Try again' })
  const failedAgain = page.waitForResponse('**/v1/audit-entries*')
  await retry.press('Enter')
  await failedAgain
  await expect(retry).toBeFocused()

  fail = false
  await retry.press('Enter')
  await expect(section.getByRole('listitem')).toHaveCount(50)
  await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
})

test('the account controls remain accessible after a language switch in dark mode', async ({ page }) => {
  await page.goto('/en-US/account')
  await page.getByRole('button', { name: 'Dark', exact: true }).click()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page.getByRole('button', { name: /Language.*English/ }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expectSettingsAccessible(page, 'Konto löschen')
})
