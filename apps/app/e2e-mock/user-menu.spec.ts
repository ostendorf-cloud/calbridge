// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'

test('keyboard navigation from the sidebar on a phone', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto('/en-US/calendars')
  await page
    .getByRole('button', { name: /Show or hide/ })
    .first()
    .press('Enter')
  const menu = page.getByRole('button', { name: /Account menu/ })
  await menu.press('Enter')
  await page.getByRole('menuitem', { name: 'Color mode' }).press('ArrowRight')
  await page.getByRole('menuitemradio', { name: 'Dark' }).press('Enter')
  await page.reload()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page
    .getByRole('button', { name: /Show or hide/ })
    .first()
    .press('Enter')
  await menu.press('Enter')
  await page.getByRole('menuitem', { name: 'Settings' }).press('Enter')
  await expect(page).toHaveURL(/settings$/)
})

test('language changes keep activity open and the menu signs out', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.route('**/v1/me', async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue()
    const account = await page.request.get('/v1/me')
    return route.fulfill({ json: { ...(await account.json()), locale: 'de' } })
  })
  await page.goto('/en-US/settings?tab=activity')
  await page.getByRole('button', { name: 'Account menu AM Anna Muster', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Language' }).press('ArrowRight')
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).press('Enter')
  await expect(page).toHaveURL(/de-DE\/settings\?tab=activity$/)
  await page.reload()
  await expect(page.locator('#activity-log')).toBeVisible()
  await page.getByRole('button', { name: /Kontomenü/ }).click()
  await page.getByRole('menuitem', { name: 'Abmelden' }).click()
  await expect(page).toHaveURL(/de-DE\/sign-in$/)
})
