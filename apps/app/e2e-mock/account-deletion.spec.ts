// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

for (const locale of ['en-US', 'de-DE']) {
  const de = locale === 'de-DE'

  const remove = de ? 'Konto löschen' : 'Delete account'
  test('request and withdraw deletion in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: de ? 'dark' : 'light' })
    await page.goto('/' + locale + '/account?panel=delete')
    await page.getByRole('button', { name: remove, exact: true }).press('Enter')
    const dialog = page.getByRole('dialog').last()
    await expect(dialog).toContainText('Microsoft')
    await expect(dialog.getByRole('link')).toHaveAttribute('href', '/v1/me/export')
    await expectAccessible(page)
    await dialog.locator('input[type=password]').fill('fixture')
    await dialog.getByRole('button', { name: de ? 'Link senden' : 'Send link' }).click()
    await page.getByRole('button', { name: de ? 'Anfrage zurückziehen' : 'Withdraw request' }).click()
    await expect(page.getByRole('button', { name: remove, exact: true })).toBeEnabled()
  })
  test('confirmation is explicit and preserves another session in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: de ? 'dark' : 'light' })
    let confirmations = 0
    page.on('request', (req) => {
      if (req.url().endsWith('/account-deletions/confirm')) confirmations++
    })
    const link = '/' + locale + '/account-deletion#' + 'a'.repeat(43)
    await page.goto(link)
    const confirm = page.getByRole('button', {
      name: de ? 'Konto endgültig löschen' : 'Delete account for good',
    })
    await expect(confirm).toBeEnabled()
    await expect(page).toHaveURL(/account-deletion$/)
    expect(confirmations).toBe(0)
    await expectAccessible(page)
    await confirm.press('Enter')
    await expect(confirm).toHaveCount(0)
    expect(confirmations).toBe(1)
    await page.goto('/' + locale + '/account?panel=delete')
    await expect(page.getByRole('button', { name: remove, exact: true })).toBeEnabled()
    await page.goto(link)
    await expect(page.getByRole('status').filter({ hasText: de ? /Link/ : /no longer works/ })).toBeVisible()
  })
}
test('without mail the session ends on submission', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=immediate')
  await page.goto('/en-US/account?panel=delete')
  await page.getByRole('button', { name: 'Delete account', exact: true }).click()
  const dialog = page.getByRole('dialog').last()
  await expect(dialog).toContainText('at once')
  await dialog.locator('input[type=password]').fill('fixture')
  await dialog.locator('button[type=submit]').click()
  await expect(page).toHaveURL(/sign-in$/)
})
