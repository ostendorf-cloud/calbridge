// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'
import { expectSettingsAccessible } from '../e2e/fixtures'

test('settings preserve a draft and load activity on demand', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  let reads = 0
  page.on('request', (req) => {
    if (req.url().includes('/v1/audit-entries')) reads++
  })
  await page.goto('/settings')
  await expect(page.locator('h1')).toHaveCount(1)
  await expectSettingsAccessible(page)
  const name = page.getByLabel('Display name')
  await name.fill('Draft')
  expect(reads).toBe(0)
  await page.getByRole('link', { name: 'Activity', exact: true }).click()
  await expect(page.locator('#activity-log li').first()).toBeVisible()
  expect(reads).toBe(1)
  await page.goBack()
  await expect(name).toHaveValue('Draft')
  await page.goForward()
  await page.reload()
  await expect(page.locator('#activity-log')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360)
})
test('legacy links retain the tab and fragment', async ({ page }) => {
  await page.goto('/settings/identities?error=identity_in_use')
  await expect(page.getByText('Could not add this sign-in method.')).toBeVisible()
  await page.goto('/settings/identities?linked=microsoft&tab=general#account')
  await expect(page.getByText('Sign-in method added.')).toBeVisible()
  await expect(page).toHaveURL(/settings\?tab=general#account$/)
  await page.reload()
  await expect(page.getByLabel('Display name')).toBeVisible()
  await expect(page.getByText('Sign-in method added.')).toHaveCount(0)
})
