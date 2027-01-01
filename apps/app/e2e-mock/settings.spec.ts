// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'
import { expectSettingsAccessible } from '../e2e/fixtures'

test('legacy links retain the tab and fragment', async ({ page }) => {
  await page.goto('/settings/identities?error=identity_in_use')
  await expect(page.getByText('Could not add this sign-in method.')).toBeVisible()
  await page.goto('/settings/identities?linked=microsoft&tab=general#account')
  await expect(page.getByText('Sign-in method added.')).toBeVisible()
  await expect(page).toHaveURL(/account\?panel=linked-sign-ins#account$/)
  await page.reload()
  await expect(page.getByRole('dialog')).toBeVisible()
  await expect(page.getByText('Sign-in method added.')).toHaveCount(0)
})
test('account panels keep failed input and refresh the menu on save', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/settings?tab=general')
  await expectSettingsAccessible(page)
  const edit = page.getByRole('button', { name: 'Edit profile' })
  await edit.press('Enter')
  const name = page.getByLabel('Display name')
  await name.fill('Draft')
  await page.route(
    '**/accounts/current/profile',
    (route) => route.fulfill({ status: 500, json: { code: 'internal' } }),
    { times: 1 },
  )
  const save = page.getByRole('button', { name: 'Save name' })
  await save.click()
  await expect(save).toBeEnabled()
  await expect(name).toHaveValue('Draft')
  await save.click()
  await page.keyboard.press('Escape')
  await expect(edit).toBeFocused()
  await expect(page.getByRole('button', { name: 'Draft' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('button', { name: 'Draft' })).toBeVisible()
  await page.getByRole('button', { name: 'Export data' }).click()
  await expect(page.getByRole('dialog').getByRole('link')).toHaveAttribute('href', '/v1/me/export')
})
test('ending other sessions survives reload', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  const devices = page.getByRole('region', { name: 'Signed-in devices' }).getByRole('listitem')
  await expect(devices).toHaveCount(2)
  await page.route(
    '**/sessions/logout-others',
    (route) => route.fulfill({ status: 500, json: { code: 'internal' } }),
    { times: 1 },
  )
  await page.getByRole('button', { name: 'Sign out all other devices' }).click()
  await expect(page.getByText('Could not sign out.')).toBeVisible()
  await expect(devices).toHaveCount(2)
  await page.getByRole('button', { name: 'Sign out all other devices' }).click()
  await expect(devices).toHaveCount(1)
  await page.reload()
  await expect(devices).toHaveText([/This device/])
})

test('signing out all sessions requires confirmation and leaves the protected page', async ({
  page,
  request,
}) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  await page.getByRole('button', { name: 'Sign out all devices', exact: true }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toBeVisible()
  expect((await request.get('/v1/me')).ok()).toBe(true)
  await confirm.getByRole('button', { name: 'Sign out all devices?' }).click()
  await expect(page).toHaveURL('/en-US/sign-in')
  expect((await request.get('/v1/me')).status()).toBe(401)
})
