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
